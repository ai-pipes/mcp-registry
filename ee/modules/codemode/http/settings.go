// Copyright (c) 2026 Aleksandr Melnik. Licensed under the mcp-registry Enterprise License (ee/LICENSE).

package http

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"

	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/app"
	"github.com/ai-pipes/mcp-registry/ee/modules/codemode/domain"
	"github.com/ai-pipes/mcp-registry/internal/modules/identity"
	"github.com/ai-pipes/mcp-registry/internal/platform/httpx"
)

// settingsPath is the code mode limits (design 9 and 11).
const settingsPath = "/api/codemode/settings"

// codeInvalidLimits is the 422 of a PUT whose limits are refused, with every field's issue.
const codeInvalidLimits = "invalid_limits"

// limitsJSON is Limits as the admin API writes it; runsPerPerson null is the cap off.
type limitsJSON struct {
	ScriptBytes   int  `json:"scriptBytes"`
	RunTimeoutMs  int  `json:"runTimeoutMs"`
	CPUMs         int  `json:"cpuMs"`
	MemoryBytes   int  `json:"memoryBytes"`
	MaxCalls      int  `json:"maxCalls"`
	ResultBytes   int  `json:"resultBytes"`
	AnswerBytes   int  `json:"answerBytes"`
	RunsPerPerson *int `json:"runsPerPerson"`
}

func limitsOf(l domain.Limits) limitsJSON {
	return limitsJSON{
		ScriptBytes: l.ScriptBytes, RunTimeoutMs: l.RunTimeoutMs, CPUMs: l.CPUMs, MemoryBytes: l.MemoryBytes,
		MaxCalls: l.MaxCalls, ResultBytes: l.ResultBytes, AnswerBytes: l.AnswerBytes, RunsPerPerson: l.RunsPerPerson,
	}
}

type boundJSON struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// orderedBounds writes the bounds in domain.LimitFields order (a map would sort them).
type orderedBounds map[string]domain.Bound

func (b orderedBounds) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, f := range domain.LimitFields {
		if i > 0 {
			buf.WriteByte(',')
		}
		v, err := json.Marshal(boundJSON{b[f].Min, b[f].Max})
		if err != nil {
			return nil, err
		}
		buf.WriteString(strconv.Quote(f) + ":")
		buf.Write(v)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

// settingsJSON is the answer of both requests: the limits, their defaults and the bounds.
type settingsJSON struct {
	Limits   limitsJSON    `json:"limits"`
	Defaults limitsJSON    `json:"defaults"`
	Bounds   orderedBounds `json:"bounds"`
}

func settingsOf(v app.SettingsView) settingsJSON {
	return settingsJSON{Limits: limitsOf(v.Limits), Defaults: limitsOf(v.Defaults), Bounds: orderedBounds(v.Bounds)}
}

type fieldJSON struct {
	Field  string `json:"field"`
	Reason string `json:"reason"`
}

// limitsErrorJSON is the 422 of refused limits: every field's issue.
type limitsErrorJSON struct {
	Error struct {
		// Kind is the error's code (a field named Code would read as a secret to the archtest).
		Kind    string      `json:"code"`
		Message string      `json:"message"`
		Fields  []fieldJSON `json:"fields"`
	} `json:"error"`
}

func writeLimitsError(w http.ResponseWriter, fields []fieldJSON) {
	var body limitsErrorJSON
	parts := make([]string, 0, len(fields))
	for _, f := range fields {
		parts = append(parts, f.Field+": "+f.Reason)
	}
	body.Error.Kind = codeInvalidLimits
	body.Error.Message = "the limits are refused: " + strings.Join(parts, "; ")
	body.Error.Fields = fields
	// 422, as httpx.StatusFor answers an invalid_* code.
	writeJSON(w, http.StatusUnprocessableEntity, body)
}

// getSettings is GET /api/codemode/settings.
func (h *rest) getSettings(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	v, err := app.GetSettings(r.Context(), h.d, p)
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsOf(v))
}

// settingsRequest is the PUT's body: every limit, runsPerPerson null for off.
type settingsRequest struct {
	Limits map[string]json.RawMessage `json:"limits"`
}

// putSettings is PUT /api/codemode/settings: 200 and the settings, or 422 with every field's issue.
// The administrator check comes first, before the body is read: a member learns nothing about the
// limits from a 400 or a 422.
func (h *rest) putSettings(w http.ResponseWriter, r *http.Request, p identity.Principal) {
	if err := app.RequireAdmin(p); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	var body settingsRequest
	if err := httpx.DecodeJSON(r, &body); err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	if body.Limits == nil {
		writeLimitsError(w, []fieldJSON{{Field: "limits", Reason: "is required"}})
		return
	}
	l, fields := parseLimits(body.Limits)
	if len(fields) > 0 {
		writeLimitsError(w, fields)
		return
	}
	v, err := app.UpdateSettings(r.Context(), h.d, p, l)
	var invalid *app.LimitsInvalid
	if errors.As(err, &invalid) {
		out := make([]fieldJSON, 0, len(invalid.Issues))
		for _, is := range invalid.Issues {
			out = append(out, fieldJSON{is.Field, is.Reason})
		}
		writeLimitsError(w, out)
		return
	}
	if err != nil {
		httpx.WriteDomainError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, settingsOf(v))
}

// parseLimits reads every limit of raw; the issues are every field missing, not an integer, out of
// its bounds or unknown, in domain.LimitFields order and then the unknown names sorted.
func parseLimits(raw map[string]json.RawMessage) (domain.Limits, []fieldJSON) {
	var l domain.Limits
	bad := map[string]string{}
	targets := map[string]*int{
		domain.FieldScriptBytes: &l.ScriptBytes, domain.FieldRunTimeoutMs: &l.RunTimeoutMs, domain.FieldCPUMs: &l.CPUMs,
		domain.FieldMemoryBytes: &l.MemoryBytes, domain.FieldMaxCalls: &l.MaxCalls, domain.FieldResultBytes: &l.ResultBytes,
		domain.FieldAnswerBytes: &l.AnswerBytes,
	}
	for _, f := range domain.LimitFields {
		v, ok := raw[f]
		switch {
		case !ok:
			bad[f] = "is required"
		case f == domain.FieldRunsPerPerson && string(bytes.TrimSpace(v)) == "null":
			l.RunsPerPerson = nil
		default:
			n, ok := integer(v)
			if !ok {
				bad[f] = "expected an integer"
				continue
			}
			if f == domain.FieldRunsPerPerson {
				l.RunsPerPerson = &n
			} else {
				*targets[f] = n
			}
		}
	}
	for _, is := range l.Check() {
		if _, ok := bad[is.Field]; !ok {
			bad[is.Field] = is.Reason
		}
	}
	var out []fieldJSON
	for _, f := range domain.LimitFields {
		if reason, ok := bad[f]; ok {
			out = append(out, fieldJSON{f, reason})
		}
	}
	var unknown []string
	for k := range raw {
		if _, ok := limitBounds[k]; !ok {
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	for _, k := range unknown {
		out = append(out, fieldJSON{k, "is not a limit"})
	}
	return l, out
}

// limitBounds are the limits' names, for spotting an unknown one.
var limitBounds = domain.Bounds()

// integer is v as an int when it is a JSON number with no fraction that an int holds.
func integer(v json.RawMessage) (int, bool) {
	var f float64
	if json.Unmarshal(v, &f) != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return 0, false
	}
	return int(f), true
}
