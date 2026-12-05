//go:build compat

package harness

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func sessionObjects(t *testing.T) string {
	t.Helper()
	c, err := dockerErr("ps", "-aq", "--filter", "label=compat.session="+session)
	if err != nil {
		t.Fatal(err)
	}
	n, err := dockerErr("network", "ls", "-q", "--filter", "label=compat.session="+session)
	if err != nil {
		t.Fatal(err)
	}
	return c + "|" + n
}

func TestFailedBootCleansUpAndExplains(t *testing.T) {
	const badKey = "bad-key-that-must-not-leak"
	before := sessionObjects(t)
	start := time.Now()
	s, err := boot(Options{Env: map[string]string{"SECRETS_KEY": badKey}}, false)
	if err == nil {
		s.teardown()
		t.Fatal("boot with an invalid SECRETS_KEY succeeded")
	}
	if time.Since(start) > 60*time.Second {
		t.Fatalf("the boot failure was not detected fast: %s", time.Since(start))
	}
	if !strings.Contains(err.Error(), "the app container is not running") || !strings.Contains(err.Error(), "SECRETS_KEY: must be base64") {
		t.Fatalf("error lacks the reason and the app log: %v", err)
	}
	if strings.Contains(err.Error(), badKey) {
		t.Fatalf("error quotes the key: %v", err)
	}
	if after := sessionObjects(t); after != before {
		t.Fatalf("leftovers after a failed boot: before %q after %q", before, after)
	}
}

func TestBootWithAMissingImageCleansUp(t *testing.T) {
	t.Setenv("COMPAT_IMAGE", "mcp-registry:does-not-exist")
	before := sessionObjects(t)
	if _, err := boot(Options{}, false); err == nil {
		t.Fatal("boot with a missing image succeeded")
	}
	if after := sessionObjects(t); after != before {
		t.Fatalf("leftovers: before %q after %q", before, after)
	}
}

// TestDoExpectingEarlyRefusalReturnsTheAnswerWhateverHappenedToTheWrite: a raw server reads the
// headers, answers 413 and closes at once without reading the 8 MiB body; the client's write
// breaks, the answer still comes back.
func TestDoExpectingEarlyRefusalReturnsTheAnswerWhateverHappenedToTheWrite(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	cookies := make(chan string, 16)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				buf := make([]byte, 4096)
				n, _ := conn.Read(buf)
				for _, line := range strings.Split(string(buf[:n]), "\r\n") {
					if v, ok := strings.CutPrefix(line, "Cookie: "); ok {
						cookies <- v
					}
				}
				_, _ = conn.Write([]byte("HTTP/1.1 413 Payload Too Large\r\nContent-Type: application/json\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"))
			}()
		}
	}()
	jar, _ := cookiejar.New(nil)
	base := "http://" + l.Addr().String()
	u, _ := url.Parse(base)
	jar.SetCookies(u, []*http.Cookie{{Name: "mcp_session", Value: "abc"}}) //nolint:gosec // G124: a cookie of a plain-http test listener, Secure would keep the jar from sending it
	c := &Client{base: base, http: newHTTPClient(jar)}
	for range 10 {
		r := c.DoExpectingEarlyRefusal(t, "POST", "/x", make([]byte, 8<<20), "Content-Type: application/json")
		if r.Status != 413 || string(r.Body) != "{}" || r.Header.Get("Content-Type") != "application/json" {
			t.Fatalf("status %d body %q header %v", r.Status, r.Body, r.Header)
		}
		// The cookie of the client's jar went out with the raw request, as http.Client.Do would send it.
		if got := <-cookies; got != "mcp_session=abc" || r.Sent.Get("Cookie") != "mcp_session=abc" {
			t.Fatalf("the raw listener saw the cookie %q, Sent says %q", got, r.Sent.Get("Cookie"))
		}
	}
	// A client without a jar sends no cookie.
	anon := &Client{base: base, http: newHTTPClient(nil)}
	if r := anon.DoExpectingEarlyRefusal(t, "POST", "/x", make([]byte, 1<<20)); r.Sent.Get("Cookie") != "" {
		t.Fatalf("a client without a jar sent %q", r.Sent.Get("Cookie"))
	}
}

// TestDoChunkedExpectingEarlyRefusalSendsNoContentLength: the raw listener sees a chunked request.
func TestDoChunkedExpectingEarlyRefusalSendsNoContentLength(t *testing.T) {
	l, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	heads := make(chan string, 4)
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = conn.Close() }()
				buf := make([]byte, 4096)
				n, _ := conn.Read(buf)
				heads <- string(buf[:n])
				_, _ = conn.Write([]byte("HTTP/1.1 413 Payload Too Large\r\nContent-Length: 2\r\nConnection: close\r\n\r\n{}"))
			}()
		}
	}()
	c := &Client{base: "http://" + l.Addr().String(), http: newHTTPClient(nil)}
	if r := c.DoChunkedExpectingEarlyRefusal(t, "POST", "/x", make([]byte, 1<<20)); r.Status != 413 {
		t.Fatalf("status %d", r.Status)
	}
	head := strings.ToLower(<-heads)
	if !strings.Contains(head, "transfer-encoding: chunked") || strings.Contains(head, "content-length") {
		t.Fatalf("the request head was:\n%s", head)
	}
	if r := c.DoExpectingEarlyRefusal(t, "POST", "/x", make([]byte, 1<<20)); r.Status != 413 {
		t.Fatalf("status %d", r.Status)
	}
	if head := strings.ToLower(<-heads); !strings.Contains(head, "content-length: 1048576") || strings.Contains(head, "transfer-encoding") {
		t.Fatalf("the sized request head was:\n%s", head)
	}
}

func TestPortTakenRecognisesDockersMessages(t *testing.T) {
	for _, msg := range []string{
		"docker run: exit status 125: docker: Error response from daemon: driver failed programming external connectivity: Bind for 127.0.0.1:5000 failed: port is already allocated",
		"listen tcp4 127.0.0.1:5000: bind: address already in use",
	} {
		if !portTaken(errors.New(msg)) {
			t.Errorf("not recognised: %s", msg)
		}
	}
	if portTaken(errors.New("docker run: exit status 125: no such image: nope")) {
		t.Error("an unrelated docker failure is taken for a busy port")
	}
}

func TestOneOffCLIContainerNeverPutsAValueOnTheCommandLine(t *testing.T) {
	s := &Stack{
		network: "compat-x", image: "img", cli: "node dist/cli.js", id: "x",
		env: map[string]string{"SECRETS_KEY": "stack-key-value", "DATABASE_URL": "postgres://u:" + "stack-password" + "@db/x", "LOG_LEVEL": "debug"},
	}
	create, extraEnv := s.oneOffCreateArgs(map[string]string{"SECRETS_KEY": "other-key-value", "EXTRA_SECRET": "extra-value", "LOG_LEVEL": ""}, true, []string{"create-server", "--secret-env", "EXTRA_SECRET"})
	line := strings.Join(create, " ")
	for _, value := range []string{"stack-key-value", "other-key-value", "stack-password", "extra-value"} {
		if strings.Contains(line, value) {
			t.Fatalf("a value is on the command line: %q", line)
		}
	}
	for _, want := range []string{"-e DATABASE_URL", "-e EXTRA_SECRET", "-e SECRETS_KEY", "-i", "img node dist/cli.js create-server --secret-env EXTRA_SECRET"} {
		if !strings.Contains(line, want) {
			t.Errorf("the arguments lack %q: %q", want, line)
		}
	}
	if strings.Contains(line, "LOG_LEVEL") {
		t.Errorf("a variable removed with an empty value is still passed: %q", line)
	}
	got := strings.Join(extraEnv, "|")
	for _, want := range []string{"SECRETS_KEY=other-key-value", "EXTRA_SECRET=extra-value", "DATABASE_URL=postgres://u:stack-password@db/x"} {
		if !strings.Contains(got, want) {
			t.Errorf("the docker environment lacks %q: %q", want, got)
		}
	}
	if strings.Contains(got, "stack-key-value") || strings.Contains(got, "LOG_LEVEL") {
		t.Errorf("an overridden or removed value is in the docker environment: %q", got)
	}
}

func TestDefaultImageAndCLIFollowTheEnvironment(t *testing.T) {
	t.Setenv("COMPAT_IMAGE", "")
	t.Setenv("COMPAT_CLI", "")
	if DefaultImage() != defaultImage || DefaultCLI() != defaultCLI {
		t.Fatalf("defaults: %q %q", DefaultImage(), DefaultCLI())
	}
	t.Setenv("COMPAT_IMAGE", "img:1")
	t.Setenv("COMPAT_CLI", "mcp-registry")
	if DefaultImage() != "img:1" || DefaultCLI() != "mcp-registry" {
		t.Fatalf("from the environment: %q %q", DefaultImage(), DefaultCLI())
	}
}

func TestCLIResultStringMasksTokensAndLinkCodes(t *testing.T) {
	r := CLIResult{Code: 1, Stdout: "sk_abcDEF123-_x\nhttp://h/login#link=ll_QWERTY-_09", Stderr: "plain"}
	got := r.String()
	for _, leaked := range []string{"abcDEF123", "QWERTY"} {
		if strings.Contains(got, leaked) {
			t.Fatalf("a credential is shown: %s", got)
		}
	}
	if !strings.Contains(got, "sk_<masked>") || !strings.Contains(got, "ll_<masked>") || !strings.Contains(got, "plain") {
		t.Fatalf("masked result: %s", got)
	}
}

func TestPublicHostAndExtraHostsReachTheContainerArguments(t *testing.T) {
	s := &Stack{
		network: "compat-x", image: "img", cli: "node dist/cli.js", id: "x", port: 4321, app: "compat-x-app",
		host: "gateway.compat.test", hosts: []string{"idp.compat.test:host-gateway"},
		env: map[string]string{"LOG_LEVEL": "debug"},
	}
	create, _ := s.oneOffCreateArgs(nil, false, []string{"sync", "x"})
	if line := strings.Join(create, " "); !strings.Contains(line, "--add-host idp.compat.test:host-gateway") || !strings.Contains(line, "--add-host host.docker.internal:host-gateway") {
		t.Fatalf("the one-off container lacks the hosts: %q", line)
	}
	if got := s.LoopbackURL(); got != "http://127.0.0.1:4321" {
		t.Fatalf("loopback URL %q", got)
	}
}

func TestLoopbackHostResolution(t *testing.T) {
	for host, want := range map[string]bool{
		"host.docker.internal": true, "gateway.compat.test": true, "idp.compat.test": true,
		"localhost": false, "example.com": false, "compat.test.evil.example": false, "notcompat.test": false,
	} {
		if got := loopbackHost(host); got != want {
			t.Errorf("loopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestPublicHostBootsAStackThatAnswersOnItsPublicName(t *testing.T) {
	s, err := boot(Options{PublicHost: "gateway.compat.test", ExtraHosts: []string{"idp.compat.test:host-gateway"}}, false)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.teardown)
	if !strings.HasPrefix(s.BaseURL, "http://gateway.compat.test:") || s.env["PUBLIC_URL"] != s.BaseURL {
		t.Fatalf("BaseURL %q, PUBLIC_URL %q", s.BaseURL, s.env["PUBLIC_URL"])
	}
	// The test process resolves *.compat.test itself, so a client of the stack works.
	c := &Client{base: s.BaseURL, http: newHTTPClient(nil)}
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, c.base+"/api/auth/methods", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/auth/methods through the public name: %d", resp.StatusCode)
	}
	out, err := dockerErr("exec", s.app, "sh", "-c", "getent hosts idp.compat.test")
	if err != nil || !strings.Contains(out, "idp.compat.test") {
		t.Fatalf("the container does not resolve the extra host: %q %v", out, err)
	}
	// A failed CLI of a stopped app is an error, not a test failure.
	_, _ = dockerErr("rm", "-f", s.app)
	if _, err := s.TryCLI("", "sync", "x"); err == nil {
		t.Fatal("TryCLI on a stopped app returned no error")
	}
}

// pinnedRef is another reference named by digest (COMPAT_REFERENCE_IMAGE), the only form -update
// accepts for a named reference.
const pinnedRef = "ts-ref:7@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestCheckUpdate(t *testing.T) {
	cases := []struct {
		name                             string
		update                           bool
		reference, referenceImage, image string
		fixed                            int    // deviations COMPAT_FIXED selects
		wantErr                          string // "" = allowed
	}{
		{"no update needs nothing", false, "", "", "go-image:1", 0, ""},
		{"update without the reference flag", true, "", "", defaultReferenceImage, 0, "COMPAT_REFERENCE=1"},
		{"update of the default reference", true, "1", "", defaultReferenceImage, 0, ""},
		{"the default image under test is not the reference", true, "1", "", defaultImage, 0, "reference image is \"" + defaultReferenceImage + "\""},
		{"the reference by tag alone is not the pinned one", true, "1", "", "ghcr.io/ai-pipes/mcp-registry:2.2.1", 0, "reference image is \"" + defaultReferenceImage + "\""},
		{"update of another image with only the flag", true, "1", "", "go-image:1", 0, "reference image is \"" + defaultReferenceImage + "\""},
		{"update of the named reference image", true, "1", pinnedRef, pinnedRef, 0, ""},
		{"the default is not the reference once another is named", true, "1", pinnedRef, defaultReferenceImage, 0, "reference image is \"" + pinnedRef + "\""},
		{"another image than the named one", true, "1", pinnedRef, "go-image:1", 0, "reference image is \"" + pinnedRef + "\""},
		{"a named reference without a digest", true, "1", "ts-ref:7", "ts-ref:7", 0, "pinned by digest"},
		{"the Go image named as the reference", true, "1", "go-image:1", "go-image:1", 0, "pinned by digest"},
		{"a digest that is not sha256", true, "1", "ts-ref@md5:abc", "ts-ref@md5:abc", 0, "pinned by digest"},
		{"the flag must be exactly 1", true, "true", "", defaultReferenceImage, 0, "COMPAT_REFERENCE=1"},
		{"the reference with decided deviations selected", true, "1", "", defaultReferenceImage, 12, "COMPAT_FIXED= (empty)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := checkUpdate(c.update, c.reference, c.referenceImage, c.image, c.fixed)
			switch {
			case c.wantErr == "" && err != nil:
				t.Fatalf("refused: %v", err)
			case c.wantErr != "" && (err == nil || !strings.Contains(err.Error(), c.wantErr)):
				t.Fatalf("error %v, want one containing %q", err, c.wantErr)
			}
		})
	}
}

func TestCheckUpdateAllowedReadsTheEnvironment(t *testing.T) {
	withRegistry(t, testRegistry) // COMPAT_FIXED unset must select something, whatever the real registry holds
	t.Setenv(FixedEnv, "")
	t.Setenv("COMPAT_REFERENCE", "1")
	t.Setenv("COMPAT_REFERENCE_IMAGE", "")
	t.Setenv("COMPAT_IMAGE", "")
	if err := CheckUpdateAllowed(true); err == nil {
		t.Fatal("-update was allowed against the default image under test, which is not the reference")
	}
	t.Setenv("COMPAT_IMAGE", defaultReferenceImage)
	if err := CheckUpdateAllowed(true); err != nil {
		t.Fatalf("the default reference under test: %v", err)
	}
	_ = os.Unsetenv(FixedEnv) // t.Setenv above restores it after the test
	if err := CheckUpdateAllowed(true); err == nil || !strings.Contains(err.Error(), "COMPAT_FIXED") {
		t.Fatalf("-update with COMPAT_FIXED unset (all) was not refused: %v", err)
	}
	t.Setenv(FixedEnv, "")
	t.Setenv("COMPAT_IMAGE", "go-image:1")
	if err := CheckUpdateAllowed(true); err == nil {
		t.Fatal("-update was allowed against an image that is not the reference")
	}
	t.Setenv("COMPAT_REFERENCE_IMAGE", "go-image:1")
	if err := CheckUpdateAllowed(true); err == nil {
		t.Fatal("-update was allowed with a named reference that is not pinned by digest")
	}
	t.Setenv("COMPAT_REFERENCE_IMAGE", pinnedRef)
	t.Setenv("COMPAT_IMAGE", pinnedRef)
	if err := CheckUpdateAllowed(true); err != nil {
		t.Fatalf("a named reference image pinned by digest: %v", err)
	}
}

func TestAppArgsPublishTheContainerPortAndKeepFileContentOffTheCommandLine(t *testing.T) {
	s := &Stack{
		app: "compat-x-app", network: "compat-x", id: "x", port: 4321, cport: 8123,
		files: map[string][]byte{"/tmp/key": []byte("file-secret-content\n")},
	}
	line := strings.Join(s.appArgs("create", "img", map[string]string{"PORT": "8123", "SECRETS_KEY_FILE": "/tmp/key"}), " ")
	for _, want := range []string{"create --name compat-x-app", "-p 127.0.0.1:4321:8123", "-e PORT=8123", "-e SECRETS_KEY_FILE=/tmp/key", " img"} {
		if !strings.Contains(line, want) {
			t.Errorf("the arguments lack %q: %q", want, line)
		}
	}
	if strings.Contains(line, "file-secret-content") || strings.Contains(line, " -d ") {
		t.Errorf("file content or -d on a create: %q", line)
	}
	if run := strings.Join(s.appArgs("run", "img", nil), " "); !strings.Contains(run, "run -d --name") {
		t.Errorf("run is not detached: %q", run)
	}
}

// Options.ExtraPorts are published on 127.0.0.1 too, each at its own host port, which PortURL names.
func TestAppArgsPublishTheExtraPortsOnTheLoopback(t *testing.T) {
	s := &Stack{app: "compat-x-app", network: "compat-x", id: "x", port: 4321, cport: 3000, extra: map[int]int{9464: 5555, 9100: 5556}}
	line := strings.Join(s.appArgs("run", "img", nil), " ")
	for _, want := range []string{"-p 127.0.0.1:4321:3000 -p 127.0.0.1:5556:9100 -p 127.0.0.1:5555:9464 "} {
		if !strings.Contains(line, want) {
			t.Errorf("the arguments lack %q: %q", want, line)
		}
	}
	if got := s.PortURL(9464); got != "http://127.0.0.1:5555" {
		t.Errorf("PortURL(9464) = %q", got)
	}
	defer func() {
		if recover() == nil {
			t.Error("PortURL of a port not in ExtraPorts did not panic")
		}
	}()
	_ = s.PortURL(1234)
}

func TestAppArgsGiveOnlyTheAppTheEgressTrapAsResolver(t *testing.T) {
	s := &Stack{app: "compat-x-app", network: "compat-x", id: "x", port: 4321, cport: 3000, cli: "mcp-registry"}
	if line := strings.Join(s.appArgs("run", "img", nil), " "); strings.Contains(line, "--dns") {
		t.Fatalf("--dns without an egress trap: %q", line)
	}
	s.dns = "192.0.2.7"
	if line := strings.Join(s.appArgs("run", "img", nil), " "); !strings.Contains(line, "--dns 192.0.2.7 ") {
		t.Fatalf("the app lacks the trap as its resolver: %q", line)
	}
	create, _ := s.oneOffCreateArgs(nil, false, []string{"sync", "x"})
	if line := strings.Join(create, " "); strings.Contains(line, "--dns") {
		t.Fatalf("a one-off CLI container got the trap: %q", line)
	}
}

func TestSecretValuesListTheBareDatabasePasswordToo(t *testing.T) {
	const pass = "pg-secret-24"
	url := "postgres://mcp:" + pass + "@db:5432/mcp"
	s := &Stack{
		dbPass: pass,
		env:    map[string]string{"DATABASE_URL": url, "SECRETS_KEY": "key-1", "LOG_LEVEL": "debug", "PUBLIC_URL": "http://localhost:1"},
	}
	got := s.SecretValues()
	for _, want := range []string{pass, url, "key-1"} {
		if !slices.Contains(got, want) {
			t.Errorf("SecretValues lacks %q: %v", want, got)
		}
	}
	if slices.Contains(got, "debug") || slices.Contains(got, "http://localhost:1") {
		t.Errorf("SecretValues lists a plain setting: %v", got)
	}
	// With the password from a file it is listed once, not twice.
	f := &Stack{dbPass: "pw-file", env: map[string]string{"PGPASSWORD_FILE": "/tmp/pw"}, files: map[string][]byte{"/tmp/pw": []byte("pw-file\n")}}
	if got := f.SecretValues(); len(got) != 1 || got[0] != "pw-file" {
		t.Errorf("SecretValues with a password file: %v", got)
	}
}

func TestScrubRemovesTheContentOfSecretFiles(t *testing.T) {
	s := &Stack{
		env:   map[string]string{"SECRETS_KEY_FILE": "/tmp/k", "OTHER_FILE": "/tmp/o"},
		files: map[string][]byte{"/tmp/k": []byte("the-key-in-a-file\n"), "/tmp/o": []byte("not-a-secret\n")},
	}
	got := s.scrub("a the-key-in-a-file b not-a-secret")
	if strings.Contains(got, "the-key-in-a-file") || !strings.Contains(got, "not-a-secret") {
		t.Fatalf("scrub: %q", got)
	}
}

// TestFilesAreInTheContainerBeforeTheAppStarts: an app that reads a *_FILE variable at once finds
// the file (create, cp, start), the key and the database password come from files, and the
// URL carries no password.
func TestFilesAreInTheContainerBeforeTheAppStarts(t *testing.T) {
	s := Start(t, Options{ //nolint:gosec // G101: file paths in a container, not credentials
		SecretsKeyFile: "/tmp/harness-key",
		PasswordFile:   "/tmp/harness-pw",
		Files:          map[string][]byte{"/tmp/harness-extra": []byte("extra\n")},
	})
	s.Answers(t)
	env, err := dockerErr("inspect", "-f", "{{range .Config.Env}}{{println .}}{{end}}", s.app)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(env, "SECRETS_KEY=") || !strings.Contains(env, "SECRETS_KEY_FILE=/tmp/harness-key") ||
		!strings.Contains(env, "PGPASSWORD_FILE=/tmp/harness-pw") || !strings.Contains(env, "DATABASE_URL=postgres://mcp@db:5432/mcp") {
		t.Fatalf("the environment of the app: %s", s.scrub(env))
	}
	// The one-off CLI container gets the files too (the CLI opens the database with the password file).
	if r := s.CLIWithEnv(t, nil, "", "--version"); r.Code != 0 {
		t.Fatalf("one-off cli: %v", r)
	}
	if r := s.CLI(t, "", "create-user", "--sub", Unique("f"), "--name", "f"); r.Code != 0 {
		t.Fatalf("cli with the password from a file: %v", r)
	}
}
