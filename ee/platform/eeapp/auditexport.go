// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package eeapp

import (
	"context"
	"encoding/base64"
	"errors"
	"log/slog"
	"math"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	auditapp "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/app"
	auditdomain "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/domain"
	auditinfra "github.com/ai-pipes/mcp-registry/ee/modules/auditexport/infra"
	"github.com/ai-pipes/mcp-registry/ee/platform/eecrypto"
	"github.com/ai-pipes/mcp-registry/ee/platform/license"
	"github.com/ai-pipes/mcp-registry/internal/kernel"
	"github.com/ai-pipes/mcp-registry/internal/platform/app"
	"github.com/ai-pipes/mcp-registry/internal/platform/config"
	"github.com/ai-pipes/mcp-registry/internal/platform/scheduler"
)

// auditExportFeature is the licence feature audit export needs.
const auditExportFeature = "audit_export"

// The module's records (exact texts: stable for operators' alerts).
const (
	msgAuditNotLicensed      = "audit export: the licence does not include audit_export; export and sealing are off"
	msgAuditNoKey            = "audit export: AUDIT_CHAIN_KEY is not set; records are numbered and exported without a hash"
	msgAuditLapsed           = "audit export: the licence no longer includes audit_export; export and sealing stopped"
	msgAuditSendingStopped   = "audit export: the licence has expired; records are sealed and kept but not sent until it is renewed"
	msgAuditRetentionIgnored = "audit export: AUDIT_RETENTION needs the audit_export feature; ignored"
	msgAuditHeadUnverified   = "audit export: the chain head does not verify; sealing stopped"
	msgAuditChainUnverified  = "audit export: the chain does not verify; chain pruning stopped"
	msgAuditHeadKeyNotHeld   = "audit export: the chain head was sealed with a key that is not configured; set AUDIT_CHAIN_KEY_PREVIOUS"
	msgAuditHeadKeyRemoved   = "audit export: the chain head was sealed with a key that is not configured; restore AUDIT_CHAIN_KEY"
)

// The module's jobs (leader only) and their periods.
const (
	jobAuditSeal       = "audit-seal"
	jobAuditCatchUp    = "audit-seal-catchup"
	jobAuditChainPrune = "audit-chain-prune"
	auditSealEvery     = 5 * time.Second
	auditExportEvery   = 2 * time.Second
	auditDailyEvery    = 24 * time.Hour
	// auditSealPassesPerRun bounds one audit-seal run: passes of at most auditapp.SealBatch
	// records, each its own transaction, until a pass seals fewer or this many ran.
	auditSealPassesPerRun = 20
)

// minChainKeyBytes is the shortest AUDIT_CHAIN_KEY, after base64 decoding.
const minChainKeyBytes = 32

// msgChainKeyShape is the refusal of a chain key (AUDIT_CHAIN_KEY or a --key-file); it never
// quotes the value.
const msgChainKeyShape = "must be base64 of at least 32 bytes (openssl rand -base64 32)"

// chainKeyBytes decodes a chain key: canonical standard base64 of at least minChainKeyBytes.
func chainKeyBytes(raw string) ([]byte, bool) {
	b, err := base64.StdEncoding.DecodeString(raw)
	if err != nil || len(b) < minChainKeyBytes || base64.StdEncoding.EncodeToString(b) != raw {
		return nil, false
	}
	return b, true
}

// auditFeatureVars are the variables of the feature; with any of them set and the feature not
// licensed, the server says so once.
var auditFeatureVars = []string{
	"AUDIT_CHAIN_KEY", "AUDIT_CHAIN_KEY_FILE", "AUDIT_CHAIN_KEY_PREVIOUS", "AUDIT_CHAIN_KEY_PREVIOUS_FILE", "AUDIT_RETENTION", "AUDIT_EXPORT_FROM",
	"AUDIT_WEBHOOK_URL", "AUDIT_WEBHOOK_SECRET", "AUDIT_WEBHOOK_SECRET_FILE",
	"AUDIT_WEBHOOK_AUTHORIZATION", "AUDIT_WEBHOOK_AUTHORIZATION_FILE",
	"AUDIT_SYSLOG_URL", "AUDIT_SYSLOG_CA_FILE", "AUDIT_STDOUT",
}

// auditSettings are AUDIT_CHAIN_KEY and AUDIT_CHAIN_KEY_PREVIOUS (decoded; unset is no key),
// AUDIT_RETENTION (rules by action prefix), AUDIT_STDOUT (on: the stdout sink) and
// AUDIT_EXPORT_FROM (start: a sink configured for the first time starts at the chain's anchor),
// AUDIT_WEBHOOK_URL with AUDIT_WEBHOOK_SECRET and AUDIT_WEBHOOK_AUTHORIZATION (the webhook sink;
// no URL = none), AUDIT_SYSLOG_URL with AUDIT_SYSLOG_CA_FILE (the syslog sink: host:port, TLS or
// not, the CA bundle and the TLS client trusting it; no URL = none); configured says some variable of the feature is set, retention that
// AUDIT_RETENTION is.
type auditSettings struct {
	key                  kernel.SecretBytes
	previous             kernel.SecretBytes
	rules                []auditdomain.Rule
	stdout               bool
	fromStart            bool
	webhookURL           string
	webhookSecret        kernel.Secret
	webhookAuthorization kernel.Secret
	syslogAddress        string
	syslogTLS            bool
	syslogCA             []byte
	syslogClient         *eecrypto.SyslogTLS
	configured           bool
	retention            bool
}

// The values of AUDIT_STDOUT and AUDIT_EXPORT_FROM, and their refusals.
const (
	msgAuditStdoutShape     = "must be on or off"
	msgAuditStdoutLevel     = "needs LOG_LEVEL info or debug"
	msgAuditExportFromShape = "must be start or unset"
	msgWebhookURLShape      = "must be https, or http to a loopback, private, link-local or 100.64/10 address or a host name"
	msgWebhookURLUserinfo   = "must not carry credentials"
	msgWebhookSecretNeeded  = "is required with AUDIT_WEBHOOK_URL"
	msgWebhookAuthShape     = "must be a header value on one line"
	msgWebhookSecretShort   = "must be at least 16 characters"
	msgSyslogURLShape       = "must be tcp://host:port or tls://host:port"
	msgSyslogURLPublic      = "tcp:// sends in clear: use tls:// for an address that is not loopback, private, link-local or 100.64/10"
	msgSyslogCANeedsURL     = "required with AUDIT_SYSLOG_CA_FILE"
	msgSyslogCANeedsTLS     = "needs a tls:// AUDIT_SYSLOG_URL"
	// minWebhookSecret is the shortest AUDIT_WEBHOOK_SECRET, in characters.
	minWebhookSecret = 16
)

// auditExportSettingsOf reads the settings; a refusal is a config.Issue naming the variable
// (AUDIT_CHAIN_KEY_FILE for the file's), never the key.
func auditExportSettingsOf(env map[string]string) (auditSettings, error) {
	var s auditSettings
	for _, v := range auditFeatureVars {
		if env[v] != "" {
			s.configured = true
		}
	}
	var err error
	if s.key, err = chainKeyVar(env, "AUDIT_CHAIN_KEY"); err != nil {
		return auditSettings{}, err
	}
	if s.previous, err = chainKeyVar(env, "AUDIT_CHAIN_KEY_PREVIOUS"); err != nil {
		return auditSettings{}, err
	}
	if v := env["AUDIT_RETENTION"]; v != "" {
		rules, err := auditdomain.ParseRetention(v)
		if err != nil {
			return auditSettings{}, config.Issue{Name: "AUDIT_RETENTION", Message: err.Error()}
		}
		s.rules, s.retention = rules, true
	}
	switch env["AUDIT_STDOUT"] {
	case "", "off":
	case "on":
		// The sink writes info records; a level that drops them would lose every one while the
		// position advances.
		switch env["LOG_LEVEL"] {
		case "warn", "error", "fatal", "silent":
			return auditSettings{}, config.Issue{Name: "AUDIT_STDOUT", Message: msgAuditStdoutLevel}
		}
		s.stdout = true
	default:
		return auditSettings{}, config.Issue{Name: "AUDIT_STDOUT", Message: msgAuditStdoutShape}
	}
	switch env["AUDIT_EXPORT_FROM"] {
	case "":
	case "start":
		s.fromStart = true
	default:
		return auditSettings{}, config.Issue{Name: "AUDIT_EXPORT_FROM", Message: msgAuditExportFromShape}
	}
	if err := webhookSettings(env, &s); err != nil {
		return auditSettings{}, err
	}
	if err := syslogSettings(env, &s); err != nil {
		return auditSettings{}, err
	}
	return s, nil
}

// webhookSettings reads AUDIT_WEBHOOK_URL, AUDIT_WEBHOOK_SECRET and AUDIT_WEBHOOK_AUTHORIZATION
// (each secret also from its _FILE twin). The URL is https, or http to a loopback or private
// address literal (loopback, private, link-local, CGNAT 100.64/10) or to a host name, whose
// resolved address the sink's dialer holds to the same rule; https goes anywhere (the operator
// chose the address: UPSTREAM_DENY_PRIVATE does not apply). It carries no credentials; the secret,
// at least 16 characters, is required with it, and neither secret is set without it. A refusal
// names the variable, never a value.
func webhookSettings(env map[string]string, s *auditSettings) error {
	secret, err := config.SecretVar(env, "AUDIT_WEBHOOK_SECRET", readTextFile)
	if err != nil {
		return err
	}
	auth, err := config.SecretVar(env, "AUDIT_WEBHOOK_AUTHORIZATION", readTextFile)
	if err != nil {
		return err
	}
	raw := env["AUDIT_WEBHOOK_URL"]
	if raw == "" {
		// A secret without the URL is a mistake (a misspelt URL variable, a removed sink).
		if secret.IsSet() {
			return config.Issue{Name: "AUDIT_WEBHOOK_URL", Message: "required with AUDIT_WEBHOOK_SECRET"}
		}
		if auth.IsSet() {
			return config.Issue{Name: "AUDIT_WEBHOOK_URL", Message: "required with AUDIT_WEBHOOK_AUTHORIZATION"}
		}
		return nil
	}
	if err := webhookURLProblem(raw); err != "" {
		return config.Issue{Name: "AUDIT_WEBHOOK_URL", Message: err}
	}
	if !secret.IsSet() || secret.Reveal() == "" {
		return config.Issue{Name: "AUDIT_WEBHOOK_SECRET", Message: msgWebhookSecretNeeded}
	}
	if utf8.RuneCountInString(secret.Reveal()) < minWebhookSecret {
		return config.Issue{Name: "AUDIT_WEBHOOK_SECRET", Message: msgWebhookSecretShort}
	}
	if auth.IsSet() && strings.ContainsFunc(auth.Reveal(), func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return config.Issue{Name: "AUDIT_WEBHOOK_AUTHORIZATION", Message: msgWebhookAuthShape}
	}
	s.webhookURL, s.webhookSecret, s.webhookAuthorization = raw, secret, auth
	return nil
}

// webhookURLProblem is the refusal of a webhook URL, "" when it is fine. The parser's error is
// never quoted (it repeats the URL, credentials included).
func webhookURLProblem(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		if strings.Contains(raw, "@") {
			return msgWebhookURLUserinfo
		}
		return msgWebhookURLShape
	}
	if u.User != nil {
		return msgWebhookURLUserinfo
	}
	host := u.Hostname()
	if host == "" {
		return msgWebhookURLShape
	}
	switch u.Scheme {
	case "https":
		return ""
	case "http":
		addr, err := netip.ParseAddr(host)
		if err != nil {
			return "" // a host name: the operator's choice
		}
		if auditinfra.PlainTextAllowed(addr) {
			return "" // and every address dialled is checked again (the sink's dialer)
		}
	}
	return msgWebhookURLShape
}

// syslogSettings reads AUDIT_SYSLOG_URL and AUDIT_SYSLOG_CA_FILE. The URL is exactly
// tcp://host:port or tls://host:port (no path, query, fragment or credentials; port 1..65535);
// tcp:// sends in clear, so an address literal must pass the webhook's plain-text rule
// (auditinfra.PlainTextAllowed) and a host name's resolved addresses are held to it by the sink's
// dialer; tls:// goes anywhere. The CA file (PEM, added to the system roots) needs a tls:// URL. A
// refusal names the variable (and the CA file's path), never the URL's credentials or the file's
// contents.
func syslogSettings(env map[string]string, s *auditSettings) error {
	raw, caPath := env["AUDIT_SYSLOG_URL"], env["AUDIT_SYSLOG_CA_FILE"]
	if raw == "" {
		if caPath != "" {
			return config.Issue{Name: "AUDIT_SYSLOG_URL", Message: msgSyslogCANeedsURL}
		}
		return nil
	}
	addr, tls, problem := syslogURL(raw)
	if problem != "" {
		return config.Issue{Name: "AUDIT_SYSLOG_URL", Message: problem}
	}
	var ca []byte
	if caPath != "" {
		if !tls {
			return config.Issue{Name: "AUDIT_SYSLOG_CA_FILE", Message: msgSyslogCANeedsTLS}
		}
		text, err := readTextFile(caPath)
		if err != nil {
			return config.Issue{Name: "AUDIT_SYSLOG_CA_FILE", Message: "cannot read the file " + caPath}
		}
		ca = []byte(text)
	}
	if tls {
		client, err := eecrypto.NewSyslogTLS(ca)
		if err != nil {
			return config.Issue{Name: "AUDIT_SYSLOG_CA_FILE", Message: "the file " + caPath + " holds no PEM certificate"}
		}
		s.syslogClient = client
	}
	s.syslogAddress, s.syslogTLS, s.syslogCA = addr, tls, ca
	return nil
}

// syslogURL is the host:port of a syslog URL and whether it is tls://, or the refusal. The
// parser's error is never quoted (it repeats the URL, credentials included).
func syslogURL(raw string) (addr string, tls bool, problem string) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "tcp" && u.Scheme != "tls") || u.Opaque != "" || u.User != nil || u.Path != "" ||
		u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || u.Hostname() == "" {
		return "", false, msgSyslogURLShape
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil || port < 1 || port > 65535 {
		return "", false, msgSyslogURLShape
	}
	tls = u.Scheme == "tls"
	if a, err := netip.ParseAddr(u.Hostname()); err == nil && !tls && !auditinfra.PlainTextAllowed(a) {
		return "", false, msgSyslogURLPublic
	}
	return u.Host, tls, ""
}

// sinkNames are the sinks s configures, in auditapp.SinkNames' order.
func (s auditSettings) sinkNames() []string {
	var out []string
	if s.webhookURL != "" {
		out = append(out, "webhook")
	}
	if s.syslogAddress != "" {
		out = append(out, "syslog")
	}
	if s.stdout {
		out = append(out, "stdout")
	}
	return out
}

// chainKeyVar reads one chain key variable (or its _FILE twin), decoded; unset is no key. A refusal
// names the variable it came from, never the key.
func chainKeyVar(env map[string]string, name string) (kernel.SecretBytes, error) {
	key, err := config.SecretVar(env, name, readTextFile)
	if err != nil || !key.IsSet() {
		return kernel.SecretBytes{}, err
	}
	b, ok := chainKeyBytes(key.Reveal())
	if !ok {
		if env[name] == "" {
			name += "_FILE"
		}
		return kernel.SecretBytes{}, config.Issue{Name: name, Message: msgChainKeyShape}
	}
	return kernel.NewSecretBytes(b), nil
}

// auditExportExtension is the audit export module. The command verify-audit is there whatever the
// licence says (an auditor checks an install whose licence lapsed). Whether lic keeps
// audit_export is judged once, while the modules are built:
//
//   - not allowed: no job, and a retention policy without rules or hold that records each run of
//     AUDIT_RETENTION_DAYS once a chain exists (lapsedRetention); one warn record before serving
//     when a variable of the feature is set (and one more for AUDIT_RETENTION, whose rules are
//     ignored: the core's AUDIT_RETENTION_DAYS alone applies).
//   - allowed: the jobs audit-seal (every 5 s), audit-seal-catchup and audit-chain-prune (daily),
//     audit-export-stdout (every 2 s) with AUDIT_STDOUT=on, and the audit retention policy: the
//     AUDIT_RETENTION rules, the hold (no record the sealer has not sealed, nor one a configured
//     sink has not delivered, is deleted) and the record of every run that deleted. Without
//     AUDIT_CHAIN_KEY one warn before serving: records are numbered without a hash.
//   - a paid licence lapses (before the start or later): only the sinks stop, with one warn record per
//     process; sealing and the hold go on, so what was not sent waits for the renewal.
//   - a trial ends later: every job and the hold stop at their next run, with one warn record per
//     process; the rules stay until a restart.
func auditExportExtension(s auditSettings, lic *license.License) app.Extension {
	return func(rt app.Runtime, _ app.Core) app.Module {
		logger, clock := rt.Logger, rt.Clock
		commands := auditCommands([]kernel.SecretBytes{s.key, s.previous}, auditapp.Deps{
			Verify: auditinfra.NewPgVerify(rt.Pool), Audit: rt.Audit, Status: auditinfra.NewPgStatus(rt.Pool), Configured: s.sinkNames(),
		})
		if !lic.Keeps(auditExportFeature, clock.Now()) {
			m := app.Module{Commands: commands, AuditRetention: lapsedRetention(s, rt)}
			if !s.configured {
				return m
			}
			retention := s.retention
			m.BeforeServing = func(context.Context) {
				logger.Warn(msgAuditNotLicensed)
				if retention {
					logger.Warn(msgAuditRetentionIgnored)
				}
			}
			return m
		}
		d := auditapp.Deps{
			Journal: auditinfra.NewPgJournal(rt.Pool), Chain: auditinfra.NewPgChain(rt.Pool), Clock: clock,
			Verify: auditinfra.NewPgVerify(rt.Pool), Audit: rt.Audit,
			Rules: s.rules, RestDays: rt.Config.AuditRetentionDays,
			Sinks: auditinfra.NewPgSinks(rt.Pool), ExportFromStart: s.fromStart,
			Streaks: auditapp.NewSinkStreaks(), Logger: logger,
		}
		var senders []auditapp.Sender
		if s.webhookURL != "" {
			senders = append(senders, webhookSender(s, clock))
		}
		var closers []func(context.Context) error
		if s.syslogAddress != "" {
			snd, closer := syslogSender(s, hostname(), logger)
			senders, closers = append(senders, snd), append(closers, closer)
		}
		if s.stdout {
			senders = append(senders, auditinfra.NewStdoutSink(logger))
		}
		for _, snd := range senders {
			d.Configured = append(d.Configured, snd.Name())
		}
		if s.key.IsSet() {
			mac := eecrypto.NewChainMAC(s.key)
			d.MAC, d.KeyFingerprint = mac, mac.Fingerprint()
		}
		if s.previous.IsSet() {
			mac := eecrypto.NewChainMAC(s.previous)
			d.Previous, d.PreviousFingerprint = mac, mac.Fingerprint()
		}
		gate := &auditGate{lic: lic, clock: clock, logger: logger}
		head := &headAlarm{logger: logger, keyless: d.MAC == nil}
		m := app.Module{
			Commands: commands,
			Closers:  closers,
			Jobs: []scheduler.Job{
				{Name: jobAuditSeal, Every: auditSealEvery, Run: gate.run(func(ctx context.Context) error {
					return head.judge(sealRun(ctx, d))
				})},
				{Name: jobAuditCatchUp, Every: auditDailyEvery, Run: gate.run(func(ctx context.Context) error {
					_, err := auditapp.CatchUp(ctx, d)
					return head.judge(err)
				})},
				{Name: jobAuditChainPrune, Every: auditDailyEvery, Run: gate.run(func(ctx context.Context) error {
					_, err := auditapp.ChainPrune(ctx, d)
					var stopped auditapp.PruneStoppedError
					switch {
					case errors.Is(err, auditapp.ErrChainDoesNotVerify):
						logger.Error(msgAuditChainUnverified)
						return nil
					case errors.As(err, &stopped):
						logger.Warn(stopped.Error())
						return nil
					}
					return err
				})},
			},
			AuditRetention: &app.AuditRetentionPolicy{
				Rules: retentionRules(s.rules),
				Hold: func(ctx context.Context) (int64, error) {
					if !gate.seals() {
						return math.MaxInt64, nil
					}
					return auditapp.HoldBound(ctx, d)
				},
				Applied: func(ctx context.Context, run app.AuditPrunedRun) error {
					return auditapp.RecordPruned(ctx, d, prunedRunOf(run))
				},
			},
		}
		for _, snd := range senders {
			m.Jobs = append(m.Jobs, scheduler.Job{Name: "audit-export-" + snd.Name(), Every: auditExportEvery, Run: gate.runSink(func(ctx context.Context) error {
				_, err := auditapp.Deliver(ctx, d, snd)
				return err
			})})
		}
		if d.MAC == nil {
			m.BeforeServing = func(context.Context) { logger.Warn(msgAuditNoKey) }
		}
		return m
	}
}

// lapsedRetention is the retention policy while the feature is off at start (an ended trial, or no
// licence for it): no rules (AUDIT_RETENTION is ignored), no hold, only the record of each run that deleted,
// once a chain exists (a pruning row under AUDIT_CHAIN_KEY when set, without a MAC otherwise), so
// records sealed before the lapse that AUDIT_RETENTION_DAYS deletes stay excused for verify-audit.
// Without AUDIT_RETENTION_DAYS the core registers no job for it.
func lapsedRetention(s auditSettings, rt app.Runtime) *app.AuditRetentionPolicy {
	d := auditapp.Deps{Chain: auditinfra.NewPgChain(rt.Pool), Clock: rt.Clock}
	if s.key.IsSet() {
		mac := eecrypto.NewChainMAC(s.key)
		d.MAC, d.KeyFingerprint = mac, mac.Fingerprint()
	}
	return &app.AuditRetentionPolicy{Applied: func(ctx context.Context, run app.AuditPrunedRun) error {
		return auditapp.RecordPrunedIfChained(ctx, d, prunedRunOf(run))
	}}
}

// webhookSender is the webhook sink of s, signing with AUDIT_WEBHOOK_SECRET.
func webhookSender(s auditSettings, clock kernel.Clock) auditapp.Sender {
	return auditinfra.NewWebhookSink(auditinfra.WebhookConfig{
		URL: s.webhookURL, Authorization: s.webhookAuthorization, Signer: eecrypto.NewWebhookSigner(s.webhookSecret), Clock: clock,
	})
}

// syslogSender is the syslog sink of s, whose messages name host, and the closer of its connection;
// logger takes its resend warnings.
func syslogSender(s auditSettings, host string, logger *slog.Logger) (auditapp.Sender, func(context.Context) error) {
	cfg := auditinfra.SyslogConfig{Address: s.syslogAddress, Hostname: host, Logger: logger}
	if s.syslogTLS {
		cfg.TLS = s.syslogClient
	}
	snd := auditinfra.NewSyslogSink(cfg)
	return snd, snd.Close
}

// hostname is the syslog messages' HOSTNAME: the machine's (the container's) name, "" when unknown.
func hostname() string {
	h, err := os.Hostname()
	if err != nil {
		return ""
	}
	return h
}

// sealRun is one audit-seal run: passes until one seals fewer than a batch (or the bound).
func sealRun(ctx context.Context, d auditapp.Deps) error {
	for range auditSealPassesPerRun {
		n, err := auditapp.SealPass(ctx, d)
		if err != nil || n < auditapp.SealBatch {
			return err
		}
	}
	return nil
}

// headAlarm turns the sealer's refusal of a head it cannot trust into one error record per failing
// streak (the seal and catch-up jobs share it; a refusal for another reason starts a new streak); a
// run that seals again ends the streak. keyless: AUDIT_CHAIN_KEY is not set, so a keyed head asks
// for the key to be restored (a key cannot be dropped once a chain was sealed with it).
type headAlarm struct {
	logger  *slog.Logger
	keyless bool
	mu      sync.Mutex
	on      string // the message of the current streak, "" outside one
}

func (a *headAlarm) judge(err error) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := ""
	switch {
	case errors.Is(err, auditapp.ErrHeadUnverified):
		msg = msgAuditHeadUnverified
	case errors.Is(err, auditapp.ErrHeadKeyNotHeld) && a.keyless:
		msg = msgAuditHeadKeyRemoved
	case errors.Is(err, auditapp.ErrHeadKeyNotHeld):
		msg = msgAuditHeadKeyNotHeld
	case err == nil:
		a.on = ""
		return nil
	default:
		return err
	}
	if a.on != msg {
		a.on = msg
		a.logger.Error(msg)
	}
	return nil
}

// auditGate judges the licence at each run; the first refusal of each kind is logged once per process.
type auditGate struct {
	lic             *license.License
	clock           kernel.Clock
	logger          *slog.Logger
	lapsed, stopped sync.Once
}

// seals reports whether the chain is still kept (sealing, chain pruning, the retention hold).
func (g *auditGate) seals() bool {
	if g.lic.Keeps(auditExportFeature, g.clock.Now()) {
		return true
	}
	g.lapsed.Do(func() { g.logger.Warn(msgAuditLapsed) })
	return false
}

// sends reports whether the sinks may send: only while the licence is in force.
func (g *auditGate) sends() bool {
	if !g.seals() {
		return false
	}
	if g.lic.Allows(auditExportFeature, g.clock.Now()) {
		return true
	}
	g.stopped.Do(func() { g.logger.Warn(msgAuditSendingStopped) })
	return false
}

func (g *auditGate) run(job func(context.Context) error) func(context.Context) error {
	return gated(g.seals, job)
}

func (g *auditGate) runSink(job func(context.Context) error) func(context.Context) error {
	return gated(g.sends, job)
}

func gated(allowed func() bool, job func(context.Context) error) func(context.Context) error {
	return func(ctx context.Context) error {
		if !allowed() {
			return nil
		}
		return job(ctx)
	}
}

func retentionRules(rules []auditdomain.Rule) []app.AuditRetentionRule {
	out := make([]app.AuditRetentionRule, len(rules))
	for i, r := range rules {
		out[i] = app.AuditRetentionRule{Prefix: r.Prefix, Days: r.Days}
	}
	return out
}

func prunedRunOf(run app.AuditPrunedRun) auditapp.PrunedRun {
	items := make([]auditapp.PrunedItem, len(run.Items))
	for i, it := range run.Items {
		items[i] = auditapp.PrunedItem{Prefix: it.Prefix, Cutoff: it.Cutoff, Deleted: it.Deleted}
	}
	return auditapp.PrunedRun{RunAt: run.RunAt, BeforeID: run.BeforeID, Items: items}
}
