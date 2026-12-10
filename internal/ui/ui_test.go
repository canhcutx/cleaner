package ui_test

import (
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"
	"testing"

	"mole-desktop/internal/ui"
)

var requiredAssets = []string{
	"index.html",
	"styles.css",
	"dom.js",
	"icons.js",
	"api.js",
	"app.js",
	"i18n/vi.js",
	"i18n/en.js",
	"views/status.js",
	"views/clean.js",
	"views/uninstall.js",
	"views/analyze.js",
	"views/optimize.js",
	"views/purge.js",
	"views/installer.js",
	"views/whitelist_history.js",
	"views/settings.js",
}

func TestEmbeddedAssetsCompleteAndValid(t *testing.T) {
	if ui.Assets == nil {
		t.Fatal("ui.Assets is nil")
	}

	for _, rel := range requiredAssets {
		data, err := fs.ReadFile(ui.Assets, rel)
		if err != nil {
			t.Fatalf("missing required embedded asset %q: %v", rel, err)
		}
		if len(strings.TrimSpace(string(data))) == 0 {
			t.Fatalf("embedded asset %q is empty", rel)
		}
	}

	indexBytes, err := fs.ReadFile(ui.Assets, "index.html")
	if err != nil {
		t.Fatalf("read index.html: %v", err)
	}
	indexHTML := string(indexBytes)

	// Must load styles.css and module app.js from self.
	if !strings.Contains(indexHTML, `href="/styles.css"`) && !strings.Contains(indexHTML, `href="styles.css"`) {
		t.Errorf("index.html must reference styles.css")
	}
	if !regexp.MustCompile(`<script\s+type="module"\s+src="/?app\.js"\s*>\s*</script>`).MatchString(indexHTML) {
		t.Errorf("index.html must load app.js as an ES module")
	}

	// Strict CSP checks on index.html: no inline scripts, no inline on* handlers, no external URLs.
	scriptTagRe := regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script>`)
	for _, m := range scriptTagRe.FindAllStringSubmatch(indexHTML, -1) {
		attrs := m[1]
		body := strings.TrimSpace(m[2])
		if !regexp.MustCompile(`(?i)\bsrc\s*=`).MatchString(attrs) {
			t.Errorf("index.html contains inline <script> without src attribute")
		}
		if body != "" {
			t.Errorf("index.html contains non-empty inline <script> body: %q", body)
		}
	}

	inlineHandlerRe := regexp.MustCompile(`(?i)\son[a-z]+\s*=`)
	if loc := inlineHandlerRe.FindString(indexHTML); loc != "" {
		t.Errorf("index.html contains CSP-violating inline event handler: %q", loc)
	}

	externalURLRe := regexp.MustCompile(`(?i)(https?:)?//`)
	if externalURLRe.MatchString(indexHTML) {
		t.Errorf("index.html must be 100%% offline and not reference external URLs")
	}

	cssBytes, err := fs.ReadFile(ui.Assets, "styles.css")
	if err != nil {
		t.Fatalf("read styles.css: %v", err)
	}
	if externalURLRe.MatchString(string(cssBytes)) {
		t.Errorf("styles.css must be 100%% offline and not reference external URLs")
	}
}

func TestI18nVietnameseAndEnglishKeysMatch(t *testing.T) {
	viBytes, err := fs.ReadFile(ui.Assets, "i18n/vi.js")
	if err != nil {
		t.Fatalf("read i18n/vi.js: %v", err)
	}
	enBytes, err := fs.ReadFile(ui.Assets, "i18n/en.js")
	if err != nil {
		t.Fatalf("read i18n/en.js: %v", err)
	}

	viMap, err := parseI18nObjectLiteral(string(viBytes))
	if err != nil {
		t.Fatalf("parse i18n/vi.js: %v", err)
	}
	enMap, err := parseI18nObjectLiteral(string(enBytes))
	if err != nil {
		t.Fatalf("parse i18n/en.js: %v", err)
	}

	if len(viMap) < 100 {
		t.Fatalf("expected comprehensive i18n catalog (>=100 keys), got %d", len(viMap))
	}

	var missingInEn []string
	for k := range viMap {
		if _, ok := enMap[k]; !ok {
			missingInEn = append(missingInEn, k)
		}
	}
	var missingInVi []string
	for k := range enMap {
		if _, ok := viMap[k]; !ok {
			missingInVi = append(missingInVi, k)
		}
	}
	sort.Strings(missingInEn)
	sort.Strings(missingInVi)

	if len(missingInEn) > 0 {
		t.Errorf("keys present in vi.js but missing in en.js: %v", missingInEn)
	}
	if len(missingInVi) > 0 {
		t.Errorf("keys present in en.js but missing in vi.js: %v", missingInVi)
	}

	placeholderRe := regexp.MustCompile(`\{[a-zA-Z0-9_]+\}`)
	for k, viVal := range viMap {
		if strings.TrimSpace(viVal) == "" {
			t.Errorf("vi.js has empty value for key %q", k)
		}
		enVal, ok := enMap[k]
		if !ok {
			continue
		}
		if strings.TrimSpace(enVal) == "" {
			t.Errorf("en.js has empty value for key %q", k)
		}
		viPlaceholders := uniqueSorted(placeholderRe.FindAllString(viVal, -1))
		enPlaceholders := uniqueSorted(placeholderRe.FindAllString(enVal, -1))
		if strings.Join(viPlaceholders, ",") != strings.Join(enPlaceholders, ",") {
			t.Errorf("placeholder mismatch for key %q: vi=%v en=%v", k, viPlaceholders, enPlaceholders)
		}
	}
}

func TestJavaScriptModulesCSPAndSyntaxValidity(t *testing.T) {
	var jsFiles []string
	err := fs.WalkDir(ui.Assets, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if !d.IsDir() && strings.HasSuffix(p, ".js") {
			jsFiles = append(jsFiles, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk ui.Assets: %v", err)
	}
	if len(jsFiles) == 0 {
		t.Fatal("no .js files found in ui.Assets")
	}

	fileContents := make(map[string]string, len(jsFiles))
	fileExports := make(map[string]map[string]bool, len(jsFiles))
	for _, file := range jsFiles {
		raw, readErr := fs.ReadFile(ui.Assets, file)
		if readErr != nil {
			t.Fatalf("read %s: %v", file, readErr)
		}
		src := string(raw)
		fileContents[file] = src

		if lexErr := validateJSLexicalStructure(src); lexErr != nil {
			t.Errorf("%s failed JS lexical/bracket check: %v", file, lexErr)
		}

		// Security & CSP checks: no innerHTML/outerHTML/insertAdjacentHTML/eval, no inline <script, no onclick= strings.
		if regexp.MustCompile(`\.(?:innerHTML|outerHTML)\b|insertAdjacentHTML|document\.write|\beval\s*\(|new\s+Function\s*\(`).MatchString(src) {
			t.Errorf("%s uses unsafe DOM/eval API; use safe DOM helpers (textContent/createElement) instead", file)
		}
		if regexp.MustCompile(`(?i)<script\b`).MatchString(src) {
			t.Errorf("%s contains <script tag literal", file)
		}
		if regexp.MustCompile(`(?i)\bonclick\s*=`).MatchString(src) {
			t.Errorf("%s contains inline onclick= attribute literal", file)
		}

		fileExports[file] = collectModuleExports(src)
	}

	// Verify every local ES module import resolves and every named import exists in target exports.
	importRe := regexp.MustCompile(`(?m)^\s*import\s+([^;]+?)\s+from\s+['"]([^'"]+)['"]\s*;?`)
	for _, file := range jsFiles {
		src := fileContents[file]
		for _, m := range importRe.FindAllStringSubmatch(src, -1) {
			clause := strings.TrimSpace(m[1])
			spec := m[2]
			if !strings.HasPrefix(spec, "./") && !strings.HasPrefix(spec, "../") {
				t.Errorf("%s has non-relative module import %q", file, spec)
				continue
			}
			resolved := path.Clean(path.Join(path.Dir(file), spec))
			if _, ok := fileContents[resolved]; !ok {
				t.Errorf("%s imports %q -> %q which does not exist in ui.Assets", file, spec, resolved)
				continue
			}

			// Validate named imports: import { a, b as c } from '...'
			if braceStart := strings.Index(clause, "{"); braceStart >= 0 {
				if braceEnd := strings.Index(clause[braceStart:], "}"); braceEnd > 0 {
					named := clause[braceStart+1 : braceStart+braceEnd]
					exports := fileExports[resolved]
					for _, part := range strings.Split(named, ",") {
						item := strings.TrimSpace(part)
						if item == "" {
							continue
						}
						orig := item
						if idx := strings.Index(item, " as "); idx >= 0 {
							orig = strings.TrimSpace(item[:idx])
						}
						if !exports[orig] {
							t.Errorf("%s imports symbol %q from %s, but %s does not export it", file, orig, resolved, resolved)
						}
					}
				}
			}
		}
	}

	appSrc := fileContents["app.js"]
	if !strings.Contains(appSrc, "window.__moleNavigate") {
		t.Errorf("app.js must define window.__moleNavigate")
	}

	apiSrc := fileContents["api.js"]
	if !strings.Contains(apiSrc, "history.replaceState") {
		t.Errorf("api.js must strip query token using history.replaceState")
	}
	if !strings.Contains(apiSrc, "X-Mole-Token") {
		t.Errorf("api.js must authenticate API calls with X-Mole-Token")
	}
}

func TestSafetyDefaultsPresentInUIModules(t *testing.T) {
	apiSrcBytes, err := fs.ReadFile(ui.Assets, "api.js")
	if err != nil {
		t.Fatalf("read api.js: %v", err)
	}
	apiSrc := string(apiSrcBytes)
	if !regexp.MustCompile(`dism\s*:\s*false`).MatchString(apiSrc) || !regexp.MustCompile(`sfc\s*:\s*false`).MatchString(apiSrc) {
		t.Errorf("api.js store must initialize optimize dism and sfc tasks to false by default")
	}
	if !regexp.MustCompile(`gameMedia\s*:\s*false`).MatchString(apiSrc) || !regexp.MustCompile(`gpuShaders\s*:\s*false`).MatchString(apiSrc) || !regexp.MustCompile(`system\s*:\s*false`).MatchString(apiSrc) {
		t.Errorf("api.js store must initialize clean gameMedia, gpuShaders, and system toggles to false by default")
	}
}

func TestUIRegressionGuardsForIMEOptimizeAndScanFailures(t *testing.T) {
	readAsset := func(rel string) string {
		b, err := fs.ReadFile(ui.Assets, rel)
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return string(b)
	}

	// 1. Uninstall & History search inputs must update locally without triggering full-view notify() on input.
	uninst := readAsset("views/uninstall.js")
	if !strings.Contains(uninst, "renderAppsListIntoHost") {
		t.Errorf("uninstall.js should incrementally re-render apps list container without tearing down search input")
	}
	if regexp.MustCompile(`focusKey:\s*'uninstall-search'[\s\S]{0,200}notify\(`).MatchString(uninst) {
		t.Errorf("uninstall.js must not call notify() inside uninstall-search input handler")
	}

	wlHist := readAsset("views/whitelist_history.js")
	if !strings.Contains(wlHist, "updateFilteredOpsView") {
		t.Errorf("whitelist_history.js should incrementally re-render operations table without tearing down search input")
	}
	if regexp.MustCompile(`focusKey:\s*'hist-search'[\s\S]{0,200}notify\(`).MatchString(wlHist) {
		t.Errorf("whitelist_history.js must not call notify() inside hist-search input handler")
	}

	// 2. Optimize view must render both previewResult and lastRunResult without hiding Dry-Run after real run.
	opt := readAsset("views/optimize.js")
	if strings.Contains(opt, "st.lastRunResult || st.previewResult") {
		t.Errorf("optimize.js must not shadow previewResult with lastRunResult")
	}
	if !strings.Contains(opt, "st.previewResult") || !strings.Contains(opt, "st.lastRunResult") {
		t.Errorf("optimize.js must render both previewResult and lastRunResult")
	}

	// 3. Purge & Installer must show failed scan job error cards when scanJob fails.
	for _, rel := range []string{"views/purge.js", "views/installer.js"} {
		src := readAsset(rel)
		if strings.Contains(src, "if (scanLog && isScanning)") {
			t.Errorf("%s must not hide scanLog when scanJob transitions to failed", rel)
		}
		if !strings.Contains(src, "st.scanJob.state === 'failed'") {
			t.Errorf("%s must display scanLog when scanJob.state === 'failed'", rel)
		}
	}

	// 4. app.js must auto-scroll .log-box to bottom on render.
	appSrc := readAsset("app.js")
	if !strings.Contains(appSrc, ".log-box") || !strings.Contains(appSrc, "scrollHeight") {
		t.Errorf("app.js must auto-scroll .log-box elements using scrollHeight")
	}
}

func TestAllStaticI18nCallsExistInDictionaries(t *testing.T) {
	viBytes, err := fs.ReadFile(ui.Assets, "i18n/vi.js")
	if err != nil {
		t.Fatalf("read i18n/vi.js: %v", err)
	}
	viMap, err := parseI18nObjectLiteral(string(viBytes))
	if err != nil {
		t.Fatalf("parse i18n/vi.js: %v", err)
	}

	tCallRe := regexp.MustCompile(`\bt\(\s*['"]([a-zA-Z0-9_.-]+)['"]`)
	err = fs.WalkDir(ui.Assets, ".", func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() || !strings.HasSuffix(p, ".js") || strings.HasPrefix(p, "i18n/") {
			return nil
		}
		raw, readErr := fs.ReadFile(ui.Assets, p)
		if readErr != nil {
			return readErr
		}
		for _, m := range tCallRe.FindAllStringSubmatch(string(raw), -1) {
			key := m[1]
			if _, ok := viMap[key]; !ok {
				t.Errorf("%s references unknown i18n key %q", p, key)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk ui.Assets: %v", err)
	}
}

func uniqueSorted(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, it := range items {
		if _, ok := seen[it]; ok {
			continue
		}
		seen[it] = struct{}{}
		out = append(out, it)
	}
	sort.Strings(out)
	return out
}

func collectModuleExports(src string) map[string]bool {
	out := make(map[string]bool)
	declRe := regexp.MustCompile(`(?m)^\s*export\s+(?:async\s+)?(?:function|const|let|var|class)\s+([A-Za-z_$][A-Za-z0-9_$]*)`)
	for _, m := range declRe.FindAllStringSubmatch(src, -1) {
		out[m[1]] = true
	}
	if strings.Contains(src, "export default") {
		out["default"] = true
	}
	listRe := regexp.MustCompile(`(?m)^\s*export\s*\{([^}]+)\}`)
	for _, m := range listRe.FindAllStringSubmatch(src, -1) {
		for _, part := range strings.Split(m[1], ",") {
			item := strings.TrimSpace(part)
			if item == "" {
				continue
			}
			if idx := strings.Index(item, " as "); idx >= 0 {
				item = strings.TrimSpace(item[idx+4:])
			}
			out[item] = true
		}
	}
	return out
}

// validateJSLexicalStructure scans an ES module source file checking string literals,
// template literals (including nested ${...} expressions), comments, regex literals,
// and exact nesting of (), [], and {}.
func validateJSLexicalStructure(src string) error {
	type ctxMode int
	const (
		modeCode ctxMode = iota
		modeTemplate
	)
	type stackFrame struct {
		opener byte
		isTpl  bool
	}

	var stack []stackFrame
	mode := modeCode
	n := len(src)

	// canPrecedeRegex tracks whether a '/' token starts a regex literal rather than division.
	canPrecedeRegex := true

	skipLineComment := func(i int) int {
		for i < n && src[i] != '\n' {
			i++
		}
		return i
	}
	skipBlockComment := func(i int) (int, error) {
		for i+1 < n {
			if src[i] == '*' && src[i+1] == '/' {
				return i + 2, nil
			}
			i++
		}
		return n, fs.ErrInvalid
	}

	for i := 0; i < n; {
		ch := src[i]
		if mode == modeTemplate {
			if ch == '\\' {
				if i+1 >= n {
					return &jsLexError{"unterminated escape in template literal"}
				}
				i += 2
				continue
			}
			if ch == '`' {
				mode = modeCode
				canPrecedeRegex = false
				i++
				continue
			}
			if ch == '$' && i+1 < n && src[i+1] == '{' {
				stack = append(stack, stackFrame{opener: '{', isTpl: true})
				mode = modeCode
				canPrecedeRegex = true
				i += 2
				continue
			}
			i++
			continue
		}

		// modeCode
		switch ch {
		case ' ', '\t', '\r', '\n':
			i++
		case '/':
			if i+1 < n && src[i+1] == '/' {
				i = skipLineComment(i + 2)
			} else if i+1 < n && src[i+1] == '*' {
				next, err := skipBlockComment(i + 2)
				if err != nil {
					return &jsLexError{"unterminated block comment"}
				}
				i = next
			} else if canPrecedeRegex {
				// Scan regex literal /.../flags
				i++
				inClass := false
				closed := false
				for i < n {
					rc := src[i]
					if rc == '\\' {
						if i+1 >= n {
							return &jsLexError{"unterminated escape in regex literal"}
						}
						i += 2
						continue
					}
					if rc == '[' {
						inClass = true
					} else if rc == ']' && inClass {
						inClass = false
					} else if rc == '/' && !inClass {
						i++
						closed = true
						break
					} else if rc == '\n' || rc == '\r' {
						return &jsLexError{"newline inside regex literal"}
					}
					i++
				}
				if !closed {
					return &jsLexError{"unterminated regex literal"}
				}
				for i < n && ((src[i] >= 'a' && src[i] <= 'z') || (src[i] >= 'A' && src[i] <= 'Z')) {
					i++
				}
				canPrecedeRegex = false
			} else {
				i++
				canPrecedeRegex = true
			}
		case '\'', '"':
			quote := ch
			i++
			closed := false
			for i < n {
				sc := src[i]
				if sc == '\\' {
					if i+1 >= n {
						return &jsLexError{"unterminated string escape"}
					}
					i += 2
					continue
				}
				if sc == quote {
					i++
					closed = true
					break
				}
				if sc == '\n' || sc == '\r' {
					return &jsLexError{"unterminated string literal before newline"}
				}
				i++
			}
			if !closed {
				return &jsLexError{"unterminated string literal"}
			}
			canPrecedeRegex = false
		case '`':
			mode = modeTemplate
			i++
		case '(', '[', '{':
			stack = append(stack, stackFrame{opener: ch})
			i++
			canPrecedeRegex = true
		case ')', ']', '}':
			if len(stack) == 0 {
				return &jsLexError{"unexpected closing delimiter " + string(ch)}
			}
			top := stack[len(stack)-1]
			expected := map[byte]byte{'(': ')', '[': ']', '{': '}'}[top.opener]
			if expected != ch {
				return &jsLexError{"mismatched delimiter: opened " + string(top.opener) + " closed with " + string(ch)}
			}
			stack = stack[:len(stack)-1]
			i++
			if top.isTpl {
				mode = modeTemplate
			} else {
				canPrecedeRegex = ch == '}'
			}
		default:
			if isIdentStart(ch) {
				start := i
				i++
				for i < n && isIdentPart(src[i]) {
					i++
				}
				word := src[start:i]
				switch word {
				case "return", "throw", "case", "else", "yield", "await", "typeof", "void", "delete", "in", "of", "new":
					canPrecedeRegex = true
				default:
					canPrecedeRegex = false
				}
			} else if ch >= '0' && ch <= '9' {
				i++
				for i < n && ((src[i] >= '0' && src[i] <= '9') || src[i] == '.' || src[i] == 'x' || src[i] == 'X' || (src[i] >= 'a' && src[i] <= 'f') || (src[i] >= 'A' && src[i] <= 'F') || src[i] == '_') {
					i++
				}
				canPrecedeRegex = false
			} else {
				i++
				canPrecedeRegex = ch != '+' && ch != '-'
			}
		}
	}

	if mode == modeTemplate {
		return &jsLexError{"unterminated template literal at EOF"}
	}
	if len(stack) > 0 {
		return &jsLexError{"unclosed delimiter " + string(stack[len(stack)-1].opener) + " at EOF"}
	}
	return nil
}

type jsLexError struct {
	msg string
}

func (e *jsLexError) Error() string {
	return e.msg
}

func isIdentStart(c byte) bool {
	return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_' || c == '$'
}

func isIdentPart(c byte) bool {
	return isIdentStart(c) || (c >= '0' && c <= '9')
}

// parseI18nObjectLiteral extracts key/value pairs from `export default { 'key': 'val', ... };`.
func parseI18nObjectLiteral(src string) (map[string]string, error) {
	result := make(map[string]string)
	start := strings.Index(src, "{")
	end := strings.LastIndex(src, "}")
	if start < 0 || end <= start {
		return nil, &jsLexError{"object literal braces not found"}
	}
	body := src[start+1 : end]
	n := len(body)
	i := 0

	skipWSAndComments := func() error {
		for i < n {
			c := body[i]
			if c == ' ' || c == '\t' || c == '\r' || c == '\n' || c == ',' {
				i++
				continue
			}
			if c == '/' && i+1 < n && body[i+1] == '/' {
				i += 2
				for i < n && body[i] != '\n' {
					i++
				}
				continue
			}
			if c == '/' && i+1 < n && body[i+1] == '*' {
				i += 2
				closed := false
				for i+1 < n {
					if body[i] == '*' && body[i+1] == '/' {
						i += 2
						closed = true
						break
					}
					i++
				}
				if !closed {
					return &jsLexError{"unterminated comment in i18n"}
				}
				continue
			}
			break
		}
		return nil
	}

	readQuoted := func() (string, error) {
		if i >= n || (body[i] != '\'' && body[i] != '"') {
			return "", &jsLexError{"expected quoted string"}
		}
		quote := body[i]
		i++
		var b strings.Builder
		for i < n {
			c := body[i]
			if c == '\\' {
				if i+1 >= n {
					return "", &jsLexError{"unterminated escape"}
				}
				i++
				esc := body[i]
				switch esc {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				case 't':
					b.WriteByte('\t')
				case '\\', '\'', '"':
					b.WriteByte(esc)
				default:
					b.WriteByte(esc)
				}
				i++
				continue
			}
			if c == quote {
				i++
				return b.String(), nil
			}
			b.WriteByte(c)
			i++
		}
		return "", &jsLexError{"unterminated string in i18n"}
	}

	for {
		if err := skipWSAndComments(); err != nil {
			return nil, err
		}
		if i >= n {
			break
		}
		var key string
		if body[i] == '\'' || body[i] == '"' {
			k, err := readQuoted()
			if err != nil {
				return nil, err
			}
			key = k
		} else if isIdentStart(body[i]) {
			kStart := i
			for i < n && (isIdentPart(body[i]) || body[i] == '.') {
				i++
			}
			key = body[kStart:i]
		} else {
			return nil, &jsLexError{"unexpected token in i18n near: " + body[i:min(n, i+30)]}
		}

		if err := skipWSAndComments(); err != nil {
			return nil, err
		}
		if i >= n || body[i] != ':' {
			return nil, &jsLexError{"expected ':' after i18n key " + key}
		}
		i++

		if err := skipWSAndComments(); err != nil {
			return nil, err
		}
		val, err := readQuoted()
		if err != nil {
			return nil, &jsLexError{"key " + key + ": " + err.Error()}
		}
		if _, dup := result[key]; dup {
			return nil, &jsLexError{"duplicate i18n key " + key}
		}
		result[key] = val
	}
	return result, nil
}
