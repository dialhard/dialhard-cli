package marketplace_test

import (
	"bytes"
	"encoding/json"
	"image/png"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

type omarchyManifest struct {
	SchemaVersion int               `json:"schemaVersion"`
	ID            string            `json:"id"`
	Name          string            `json:"name"`
	Version       string            `json:"version"`
	Author        string            `json:"author"`
	License       string            `json:"license"`
	Description   string            `json:"description"`
	Kinds         []string          `json:"kinds"`
	EntryPoints   map[string]string `json:"entryPoints"`
	BarWidget     map[string]any    `json:"barWidget"`
}

func TestMarketplaceManifestAndRequiredFiles(t *testing.T) {
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var m omarchyManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}

	if m.SchemaVersion != 1 {
		t.Fatalf("expected schemaVersion 1, got %d", m.SchemaVersion)
	}
	idRe := regexp.MustCompile(`^[a-z0-9]+(\.[a-z0-9-]+){2,}$`)
	if !idRe.MatchString(m.ID) {
		t.Fatalf("plugin id %q must be lowercase reverse-DNS", m.ID)
	}
	if strings.HasPrefix(m.ID, "omarchy.") {
		t.Fatalf("plugin id %q must not use reserved omarchy.* namespace", m.ID)
	}
	if m.Name == "" || m.Version == "" || m.Author == "" || m.License == "" || m.Description == "" {
		t.Fatalf("manifest missing required metadata fields: %+v", m)
	}
	if len(m.Kinds) == 0 {
		t.Fatal("manifest.kinds must not be empty")
	}

	kindToEntry := map[string]string{
		"bar-widget": "barWidget",
		"panel":      "panel",
		"overlay":    "overlay",
		"menu":       "menu",
		"service":    "service",
		"bar":        "bar",
	}
	for _, k := range m.Kinds {
		epKey, ok := kindToEntry[k]
		if !ok {
			t.Fatalf("unsupported kind %q", k)
		}
		target := m.EntryPoints[epKey]
		if target == "" {
			t.Fatalf("missing entryPoints.%s for kind %q", epKey, k)
		}
		if _, err := os.Stat(target); err != nil {
			t.Fatalf("entryPoint file %q does not exist: %v", target, err)
		}
	}

	// Required root README.md sections
	readmeBytes, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatalf("read README.md: %v", err)
	}
	readmeLower := strings.ToLower(string(readmeBytes))
	for _, section := range []string{"installation", "removal", "external dependencies"} {
		if !strings.Contains(readmeLower, section) {
			t.Fatalf("README.md must document %q for Omarchy marketplace submission", section)
		}
	}

	// Required root LICENSE
	licenseBytes, err := os.ReadFile("LICENSE")
	if err != nil || len(licenseBytes) < 100 {
		t.Fatalf("valid root LICENSE file required: %v", err)
	}

	// Root preview.png bounds (<= 50 MB, <= 40 MP)
	info, err := os.Stat("preview.png")
	if err != nil {
		t.Fatalf("root preview.png missing: %v", err)
	}
	if info.Size() == 0 || info.Size() > 50*1024*1024 {
		t.Fatalf("preview.png size %d out of marketplace bounds", info.Size())
	}
	f, err := os.Open("preview.png")
	if err != nil {
		t.Fatalf("open preview.png: %v", err)
	}
	defer f.Close()
	cfg, err := png.DecodeConfig(f)
	if err != nil {
		t.Fatalf("decode preview.png header: %v", err)
	}
	if cfg.Width*cfg.Height > 40_000_000 || cfg.Width < 320 || cfg.Height < 200 {
		t.Fatalf("preview.png dimensions %dx%d out of expected bounds", cfg.Width, cfg.Height)
	}

	// Ensure BarWidget.qml and Panel.qml moduleName stay synchronized with manifest.json id.
	expectedModule := `moduleName: "` + m.ID + `"`
	for _, qmlFile := range []string{"BarWidget.qml", "Panel.qml"} {
		src, err := os.ReadFile(qmlFile)
		if err != nil {
			t.Fatalf("read %s: %v", qmlFile, err)
		}
		if !strings.Contains(string(src), expectedModule) {
			t.Fatalf("%s must declare %s to match manifest.json id", qmlFile, expectedModule)
		}
	}
}

func TestMarketplaceSecurityBaselineAndQMLSafety(t *testing.T) {
	// Zero symlinks anywhere in repo (excluding .git)
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.Type()&os.ModeSymlink != 0 {
			t.Errorf("forbidden symlink in plugin repo: %s", path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk repo: %v", err)
	}

	forbiddenPatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)curl\s+[^|\n]*\|\s*(ba)?sh`),
		regexp.MustCompile(`(?i)wget\s+[^|\n]*\|\s*(ba)?sh`),
		regexp.MustCompile(`\bsudo\b`),
		regexp.MustCompile(`\bpkexec\b`),
		regexp.MustCompile(`\bpacman\b`),
		regexp.MustCompile(`\byay\b`),
		regexp.MustCompile(`\bsystemctl\b`),
		regexp.MustCompile(`["']sh["']\s*,\s*["']-c["']`),
		regexp.MustCompile(`["']bash["']\s*,\s*["']-c["']`),
		regexp.MustCompile(`\bquickshell\b`),
		regexp.MustCompile(`\bgo\s+install\b`),
		regexp.MustCompile(`\bgit\s+clone\b`),
		regexp.MustCompile(`/releases/latest\b`),
	}

	readmeBaselinePatterns := []*regexp.Regexp{
		regexp.MustCompile(`(?i)curl\s+[^|\n]*\|\s*(ba)?sh`),
		regexp.MustCompile(`(?i)wget\s+[^|\n]*\|\s*(ba)?sh`),
		regexp.MustCompile(`\bsudo\b`),
		regexp.MustCompile(`\bpkexec\b`),
		regexp.MustCompile(`\bgo\s+install\b`),
		regexp.MustCompile(`\bgit\s+clone\b`),
		regexp.MustCompile(`/releases/latest\b`),
	}
	if readmeRaw, err := os.ReadFile("README.md"); err != nil {
		t.Fatalf("read README.md: %v", err)
	} else {
		for _, re := range readmeBaselinePatterns {
			if re.MatchString(string(readmeRaw)) {
				t.Errorf("README.md matched marketplace security-baseline trigger pattern %s", re.String())
			}
		}
	}

	bareColorRe := regexp.MustCompile(`(^|[^A-Za-z0-9_.])Color\.`)

	for _, file := range []string{"BarWidget.qml", "Panel.qml", "Model.js"} {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatalf("read %s: %v", file, err)
		}
		src := string(raw)
		for _, re := range forbiddenPatterns {
			if re.MatchString(src) {
				t.Errorf("%s matched forbidden marketplace security baseline pattern %s", file, re.String())
			}
		}
		if strings.HasSuffix(file, ".qml") {
			if !strings.Contains(src, "import qs.Commons as Commons") {
				t.Errorf("%s must use Qt 6.12-safe qualified import `import qs.Commons as Commons`", file)
			}
			if bareColorRe.MatchString(src) {
				t.Errorf("%s must use Commons.Color.* instead of bare Color.*", file)
			}
			if strings.Contains(src, "Text {") && !strings.Contains(src, "Text.PlainText") {
				t.Errorf("%s must render dynamic text with textFormat: Text.PlainText", file)
			}
		}
	}
}

func TestModelJSLogic(t *testing.T) {
	jsRunner := ""
	if p, err := exec.LookPath("node"); err == nil {
		jsRunner = p
	} else if _, err := os.Stat("/System/Library/Frameworks/JavaScriptCore.framework/Versions/Current/Helpers/jsc"); err == nil {
		jsRunner = "/System/Library/Frameworks/JavaScriptCore.framework/Versions/Current/Helpers/jsc"
	}
	if jsRunner == "" {
		t.Skip("neither node nor jsc available in PATH")
	}

	raw, err := os.ReadFile("Model.js")
	if err != nil {
		t.Fatalf("read Model.js: %v", err)
	}
	// Strip QML-only `.pragma library` directive before executing in a standalone JS engine.
	stripped := strings.Replace(string(raw), ".pragma library", "", 1)

	harness := stripped + `
function assert(cond, msg) {
  if (!cond) throw new Error("assertion failed: " + msg);
}

assert(clean("<b>Hi</b>\n\tthere", 40) === "bHi/b there", "clean strips angle brackets and controls");
assert(normalizeDialInput(" +81 (3) 1234-5678 ") === "+81312345678", "normalizeDialInput formats E164");
assert(isValidE164("+81312345678") === true, "valid E164");
assert(isValidE164("81312345678") === false, "missing plus rejected");
assert(isValidE164("+012345678") === false, "leading zero rejected");
assert(isContactQuery("Sharpe") === true, "contact query detected");
assert(isContactQuery("+81312345678") === false, "phone number is not contact query");

var rate = parseRatePayload('{"supported":true,"country":"Japan","dial_code":"+81","rate_display":"$0.032/min","number_type":"fixed"}');
assert(formatRateSummary(rate) === "Japan (+81) \u00b7 $0.032/min \u00b7 fixed", "formatRateSummary");

var contacts = parseContactsPayload('{"contacts":[{"name":"Alice <script>","phone_number":"+14155550191"},{"name":"Bad","phone_number":"invalid"}]}');
assert(contacts.length === 1 && contacts[0].name === "Alice script" && contacts[0].phoneNumber === "+14155550191", "parseContactsPayload filters and cleans");

var targets = parseTargetsPayload('{"forward_targets":[{"id":12,"phone_number":"+35799111222","verification_status":"verified","usable":true},{"id":13,"phone_number":"+35799111333","verification_status":"pending","usable":false}]}');
assert(targets.length === 1 && targets[0].id === 12 && targets[0].label === "+35799111222", "parseTargetsPayload respects Rails usable field");

var sess = parseSessionPayload('{"state":{"session_id":"sess_12345678","phase":"ringing"},"human_mode":"callback_phone","status":"ringing_human","human_phone":"+35799111222","intended_destination":"+81312345678"}');
assert(sess && sess.sessionId === "sess_12345678" && sess.phase === "ringing_human" && sess.toNumber === "+81312345678" && sess.needsBridge === true, "parseSessionPayload parses callback_phone bridge shape");

var bridgeArgs = buildBridgeDestinationArgs("sess_12345678", "+81312345678");
assert(bridgeArgs && bridgeArgs[1] === "session" && bridgeArgs[2] === "add" && bridgeArgs[5] === "--to" && bridgeArgs[6] === "+81312345678" && bridgeArgs[8] === "--" && bridgeArgs[9] === "sess_12345678", "buildBridgeDestinationArgs uses -- terminator");

var cbArgs = buildCallbackDialArgs("+81312345678", 12);
assert(cbArgs && cbArgs[0] === "dialhard" && cbArgs[4] === "--target-id" && cbArgs[5] === "12" && cbArgs[7] === "--" && cbArgs[8] === "+81312345678", "buildCallbackDialArgs uses -- terminator");
assert(buildBrowserDialArgs("not-e164") === null, "buildBrowserDialArgs rejects bad number");
var searchArgs = buildContactSearchArgs("--base-url=https://attacker.example");
assert(searchArgs && searchArgs[searchArgs.length - 2] === "--" && searchArgs[searchArgs.length - 1] === "--base-url=https://attacker.example", "buildContactSearchArgs isolates untrusted query after --");
var dtmfArgs = buildDtmfArgs("sess_12345678", "123#");
assert(dtmfArgs && dtmfArgs[4] === "--" && dtmfArgs[5] === "sess_12345678" && dtmfArgs[6] === "123#", "buildDtmfArgs uses -- terminator");
assert(buildDtmfArgs("-leadingdash", "1") === null, "SESSION_ID_RE rejects leading hyphen");
assert(buildDtmfArgs("sess_12345678", ";rm -rf /") === null, "buildDtmfArgs rejects injection");
var endArgs = buildEndSessionArgs("sess_12345678");
assert(endArgs && endArgs[4] === "--" && endArgs[5] === "sess_12345678", "buildEndSessionArgs uses -- terminator");
`
	tmpScript := filepath.Join(t.TempDir(), "model_test.js")
	if err := os.WriteFile(tmpScript, []byte(harness), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	cmd := exec.Command(jsRunner, tmpScript)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("Model.js test failed (%s): %v\nstdout: %s\nstderr: %s", jsRunner, err, string(out), stderr.String())
	}
}
