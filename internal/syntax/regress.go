package syntax

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RegressOutcome is the declared behaviour of a regress/*.quill file.
type RegressOutcome string

const (
	RegressAccepted RegressOutcome = "ACCEPTED"
	RegressRejected RegressOutcome = "REJECTED"
)

// RegressPhase names which pipeline stage must refuse a REJECTED file.
type RegressPhase string

const (
	RegressParse RegressPhase = "parse"
	RegressCheck RegressPhase = "check"
	// RegressEmit marks a file that parses and checks and that the emitter refuses, as an
	// initializer cycle between written implementations. The emit package runs these.
	RegressEmit RegressPhase = "emit"
)

// RegressRole places a file in the generated feature table.
type RegressRole string

const (
	RoleMustCompile RegressRole = "must-compile"
	RoleMustReject  RegressRole = "must-reject"
	RoleKnownDefect RegressRole = "known-defect"
)

// RegressDecl is the machine-readable header of a regress file.
//
// A test asserts Outcome. ACCEPTED means parse+check succeed today (a fixed pin
// or an open acceptance bug). REJECTED means the named Diagnostic appears at
// Phase. Role feeds doc/features.md. Host names the build host the file is checked
// for: empty is a server build, the checker's default, and "browser" is a browser
// build, which refuses a module that needs a server (design.md#server-host).
type RegressDecl struct {
	Path        string
	ID          string
	Outcome     RegressOutcome
	Phase       RegressPhase // required when Outcome is REJECTED
	Diagnostic  string       // required when Outcome is REJECTED; matched as a substring
	Feature     string
	Role        RegressRole
	Host        string
	Source      string
	HeaderLines int // number of leading comment/blank lines consumed
}

// A stage is a step of the pipeline: parse, check, then emit. A REJECTED file is refused
// at its Phase and never gets past it; an ACCEPTED file passes every stage. These two
// predicates are the only place that rule is written, so a test that walks the corpus
// asks for the files it applies to and filters nothing by hand.

func stageRank(p RegressPhase) int {
	switch p {
	case RegressParse:
		return 0
	case RegressCheck:
		return 1
	}
	return 2
}

// Reaches reports whether the file gets as far as stage, whether or not the stage
// accepts it. A file refused at stage reaches it; a file refused earlier does not.
func (d RegressDecl) Reaches(stage RegressPhase) bool {
	return d.Outcome == RegressAccepted || stageRank(d.Phase) >= stageRank(stage)
}

// Passes reports whether the stage accepts the file: it reaches stage and is not
// refused there.
func (d RegressDecl) Passes(stage RegressPhase) bool {
	return d.Outcome == RegressAccepted || stageRank(d.Phase) > stageRank(stage)
}

// RefusedAt reports whether the file is REJECTED at stage.
func (d RegressDecl) RefusedAt(stage RegressPhase) bool {
	return d.Outcome == RegressRejected && d.Phase == stage
}

// LoadRegressReaching reads the corpus files that reach stage, with the declared
// refusals at that stage among them.
func LoadRegressReaching(dir string, stage RegressPhase) ([]RegressDecl, error) {
	return loadRegressWhere(dir, func(d RegressDecl) bool { return d.Reaches(stage) })
}

// LoadRegressRefused reads the corpus files declared REJECTED at stage.
func LoadRegressRefused(dir string, stage RegressPhase) ([]RegressDecl, error) {
	return loadRegressWhere(dir, func(d RegressDecl) bool { return d.RefusedAt(stage) })
}

// LoadRegressPassing reads the corpus files that stage accepts.
func LoadRegressPassing(dir string, stage RegressPhase) ([]RegressDecl, error) {
	return loadRegressWhere(dir, func(d RegressDecl) bool { return d.Passes(stage) })
}

func loadRegressWhere(dir string, keep func(RegressDecl) bool) ([]RegressDecl, error) {
	all, err := LoadRegressDir(dir)
	if err != nil {
		return nil, err
	}
	var out []RegressDecl
	for _, d := range all {
		if keep(d) {
			out = append(out, d)
		}
	}
	return out, nil
}

// LoadRegressDir reads every *.quill file under dir and parses its header.
func LoadRegressDir(dir string) ([]RegressDecl, error) {
	entries, err := filepath.Glob(filepath.Join(dir, "*.quill"))
	if err != nil {
		return nil, err
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("regress directory %s has no .quill files", dir)
	}
	out := make([]RegressDecl, 0, len(entries))
	for _, path := range entries {
		decl, err := LoadRegressFile(path)
		if err != nil {
			return nil, err
		}
		out = append(out, decl)
	}
	return out, nil
}

// LoadRegressFile reads one regress file and its declaration header.
func LoadRegressFile(path string) (RegressDecl, error) {
	source, err := os.ReadFile(path)
	if err != nil {
		return RegressDecl{}, err
	}
	decl, err := ParseRegressHeader(string(source))
	if err != nil {
		return RegressDecl{}, fmt.Errorf("%s: %w", path, err)
	}
	decl.Path = path
	if decl.ID == "" {
		decl.ID = strings.TrimSuffix(filepath.Base(path), ".quill")
	}
	decl.Source = string(source)
	return decl, nil
}

// ParseRegressHeader reads leading `-- key: value` lines until a non-header line.
func ParseRegressHeader(source string) (RegressDecl, error) {
	var decl RegressDecl
	lines := strings.Split(source, "\n")
	i := 0
	for ; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		if line == "" {
			continue
		}
		if !strings.HasPrefix(line, "--") {
			break
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "--"))
		if body == "" || body == "quill-regress" {
			continue
		}
		key, value, ok := strings.Cut(body, ":")
		if !ok {
			return RegressDecl{}, fmt.Errorf("header line %d: want `-- key: value`, got %q", i+1, line)
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		switch key {
		case "id":
			decl.ID = value
		case "outcome":
			decl.Outcome = RegressOutcome(value)
		case "phase":
			decl.Phase = RegressPhase(value)
		case "diagnostic":
			decl.Diagnostic = value
		case "feature":
			decl.Feature = value
		case "role":
			decl.Role = RegressRole(value)
		case "host":
			if value != "browser" {
				return RegressDecl{}, fmt.Errorf("header line %d: host must be browser, got %q; a file with no host line is checked for a server", i+1, value)
			}
			decl.Host = value
		case "note":
			// free-form; ignored by the machine
		default:
			return RegressDecl{}, fmt.Errorf("header line %d: unknown key %q", i+1, key)
		}
	}
	decl.HeaderLines = i
	if decl.Outcome != RegressAccepted && decl.Outcome != RegressRejected {
		return RegressDecl{}, fmt.Errorf("outcome must be ACCEPTED or REJECTED, got %q", decl.Outcome)
	}
	if decl.Feature == "" {
		return RegressDecl{}, fmt.Errorf("feature is required")
	}
	if decl.Role != RoleMustCompile && decl.Role != RoleMustReject && decl.Role != RoleKnownDefect {
		return RegressDecl{}, fmt.Errorf("role must be must-compile, must-reject, or known-defect, got %q", decl.Role)
	}
	if decl.Outcome == RegressRejected {
		if decl.Phase != RegressParse && decl.Phase != RegressCheck && decl.Phase != RegressEmit {
			return RegressDecl{}, fmt.Errorf("REJECTED requires phase parse, check or emit, got %q", decl.Phase)
		}
		if decl.Diagnostic == "" {
			return RegressDecl{}, fmt.Errorf("REJECTED requires diagnostic")
		}
	}
	return decl, nil
}
