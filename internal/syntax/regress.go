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
// Phase. Role feeds doc/features.md.
type RegressDecl struct {
	Path        string
	ID          string
	Outcome     RegressOutcome
	Phase       RegressPhase // required when Outcome is REJECTED
	Diagnostic  string       // required when Outcome is REJECTED; matched as a substring
	Feature     string
	Role        RegressRole
	Source      string
	HeaderLines int // number of leading comment/blank lines consumed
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
		if decl.Phase != RegressParse && decl.Phase != RegressCheck {
			return RegressDecl{}, fmt.Errorf("REJECTED requires phase parse or check, got %q", decl.Phase)
		}
		if decl.Diagnostic == "" {
			return RegressDecl{}, fmt.Errorf("REJECTED requires diagnostic")
		}
	}
	return decl, nil
}
