package gen

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"quill/internal/testutil"
)

// Classes of O4 finding, beside the classes in oracle_test.go.
const (
	classWireEncode = "wire-encode"
	classWireDecode = "wire-decode"
	classWireAccept = "wire-accepts-mutant"
	classWireReject = "wire-rejects-bad-path"
)

// wireRunner calls the compiled program's derived functions on every sample and
// prints one line of JSON per sample: what Encode wrote, whether Decode of the
// expected JSON gave back the value, and what Decode said of each edited JSON.
const wireRunner = `import * as m from "./program.js";
import { readFileSync } from "node:fs";
const samples = JSON.parse(readFileSync("samples.json", "utf8"));
const results = samples.map((s, i) => {
  const r = { encoded: m["wenc" + i](undefined), same: m["wsame" + i](JSON.parse(s.expected)), mutants: [] };
  for (const mu of s.mutations) {
    const d = m["wdec" + s.decl](JSON.parse(mu.json));
    r.mutants.push({ tag: d._tag, paths: d._tag === "Err" ? d.cause.failures.map((f) => f.path) : [] });
  }
  return r;
});
// JSON.stringify drops a key whose value is undefined, which would hide an Encode
// that writes {a: undefined} for a None; the replacer keeps it visible.
console.log(JSON.stringify(results, (_, v) => (v === undefined ? "\u0000undefined" : v)));
`

// checkWire is oracle O4. It runs the program's derived Encode and Decode under node
// and compares them with the expected JSON the generator wrote from the type model:
// Encode(v) equals it, Decode of it gives v back, and Decode of each edited copy
// fails at the edited path.
func checkWire(p *Program) outcome {
	dir, _, failed := build(p)
	if failed != nil {
		return *failed
	}
	defer os.RemoveAll(dir)
	return runWire(dir, p.Wire)
}

// runWire runs the samples of w against the modules built into dir.
func runWire(dir string, w *Wire) outcome {
	type sample struct {
		Decl      int         `json:"decl"`
		Expected  string      `json:"expected"`
		Mutations []WMutation `json:"mutations"`
	}
	var samples []sample
	for _, s := range w.Samples {
		samples = append(samples, sample{s.Decl, s.Expected, s.Mutations})
	}
	text, _ := json.Marshal(samples)
	for name, content := range map[string]string{"samples.json": string(text), "wire.mjs": wireRunner} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			return outcome{classGeneratorBug, err.Error()}
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), runTimeout)
	defer cancel()
	command := testutil.NodeCommand(ctx, "node", filepath.Join(dir, "wire.mjs"))
	command.Dir = dir
	var stderr strings.Builder
	command.Stderr = &stderr
	stdout, err := command.Output()
	if err != nil {
		return outcome{classNodeError, errorLine(stderr.String())}
	}
	var results []struct {
		Encoded any  `json:"encoded"`
		Same    bool `json:"same"`
		Mutants []struct {
			Tag   string   `json:"tag"`
			Paths []string `json:"paths"`
		} `json:"mutants"`
	}
	if err := json.Unmarshal(stdout, &results); err != nil {
		return outcome{classGeneratorBug, fmt.Sprintf("wire runner output %q: %v", stdout, err)}
	}
	for i, r := range results {
		s := w.Samples[i]
		var want any
		_ = json.Unmarshal([]byte(s.Expected), &want)
		if marshal(r.Encoded) != marshal(want) {
			return outcome{classWireEncode, fmt.Sprintf("sample %d: Encode wrote %s, the type model says %s", i, marshal(r.Encoded), s.Expected)}
		}
		if !r.Same {
			return outcome{classWireDecode, fmt.Sprintf("sample %d: Decode of %s did not give the value back", i, s.Expected)}
		}
		for j, mu := range r.Mutants {
			edit := s.Mutations[j]
			if mu.Tag != "Err" {
				return outcome{classWireAccept, fmt.Sprintf("sample %d: Decode accepted %s (%s)", i, edit.JSON, edit.Kind)}
			}
			if !slices.Contains(mu.Paths, edit.Path) {
				return outcome{classWireReject, fmt.Sprintf("sample %d: Decode of %s (%s) failed at %v, want %s", i, edit.JSON, edit.Kind, mu.Paths, edit.Path)}
			}
		}
	}
	return outcome{classOK, ""}
}

// wireForms says which derived forms a program's declarations and samples use.
type wireForms struct {
	record, payloadUnion, enumeration, singleCtor, array, optionSome, optionNone,
	inlineRecord, namedField, recursive, wrongType, missingField, wrongTag, objectMember, mutual bool
}

func wireFormsOf(w *Wire) wireForms {
	var f wireForms
	var walk func(self string, t WType)
	walk = func(self string, t WType) {
		switch t.Kind {
		case WArray:
			f.array = true
			walk(self, *t.Elem)
		case WOption:
			walk(self, *t.Elem)
		case WRecord:
			f.inlineRecord = true
			for _, field := range t.Fields {
				walk(self, field.Type)
			}
		case WNamed:
			f.namedField = true
			f.recursive = f.recursive || t.Name == self
		}
	}
	member := func(fields []WField) {
		for _, field := range fields {
			f.objectMember = f.objectMember || field.Name == "constructor" && field.Type.Kind == WOption
		}
	}
	for _, d := range w.Decls {
		member(d.Record)
		for _, field := range d.Record {
			walk(d.Name, field.Type)
		}
		for _, c := range d.Ctors {
			member(c.Fields)
			for _, field := range c.Fields {
				walk(d.Name, field.Type)
			}
		}
		switch {
		case d.Record != nil:
			f.record = true
		case len(d.Ctors) == 1:
			f.singleCtor = true
		case d.enumeration():
			f.enumeration = true
		default:
			f.payloadUnion = true
		}
	}
	f.mutual = hasMutualReference(w)
	for _, s := range w.Samples {
		for _, m := range s.Mutations {
			f.wrongType = f.wrongType || m.Kind == "wrong-type"
			f.missingField = f.missingField || m.Kind == "missing-field"
			f.wrongTag = f.wrongTag || m.Kind == "wrong-tag"
		}
		// An option field is Some or None in a record or constructor value.
		d := w.decl(w.Decls[s.Decl].Name)
		fields := d.Record
		for _, c := range d.Ctors {
			if c.Name == s.Value.Ctor {
				fields = c.Fields
			}
		}
		for i, field := range fields {
			if field.Type.Kind == WOption {
				f.optionSome = f.optionSome || s.Value.Vals[i].Some
				f.optionNone = f.optionNone || !s.Value.Vals[i].Some
			}
		}
	}
	return f
}

func firstWireProgram(t *testing.T, what string, want func(wireForms) bool) *Program {
	t.Helper()
	for seed := uint64(0); seed < 800; seed++ {
		result, _, err := Generate(seedBytes(seed, 120+int(seed%100)*3))
		if err == nil && want(wireFormsOf(result.Program.Wire)) {
			return result.Program
		}
	}
	t.Fatalf("none of 800 generated programs has %s", what)
	return nil
}

// Each derived form appears in a generated program, and the compiled Encode and
// Decode agree with the expected JSON (O4).
func TestGeneratedProgramsUseEachDerivedForm(t *testing.T) {
	forms := []struct {
		name string
		want func(wireForms) bool
	}{
		{"a derived record", func(f wireForms) bool { return f.record }},
		{"a union with payloads", func(f wireForms) bool { return f.payloadUnion }},
		{"an enumeration", func(f wireForms) bool { return f.enumeration }},
		{"a one-constructor union", func(f wireForms) bool { return f.singleCtor }},
		{"an array field", func(f wireForms) bool { return f.array }},
		{"an option field that is Some", func(f wireForms) bool { return f.optionSome }},
		{"an option field that is None", func(f wireForms) bool { return f.optionNone }},
		{"an inline record field", func(f wireForms) bool { return f.inlineRecord }},
		{"a field of a derived type", func(f wireForms) bool { return f.namedField }},
		{"a recursive type", func(f wireForms) bool { return f.recursive }},
		{"a wrong-type mutation", func(f wireForms) bool { return f.wrongType }},
		{"a missing-field mutation", func(f wireForms) bool { return f.missingField }},
		{"an option field named like an Object member", func(f wireForms) bool { return f.objectMember }},
		{"two types that refer to each other", func(f wireForms) bool { return f.mutual }},
		{"a wrong-tag mutation", func(f wireForms) bool { return f.wrongTag }},
	}
	for _, form := range forms {
		t.Run(form.name, func(t *testing.T) {
			p := firstWireProgram(t, form.name, form.want)
			if got := checkWire(p); got.Class != classOK {
				t.Fatalf("O4 says %s: %s\n%s", got.Class, got.Detail, p.Source())
			}
		})
	}
}

// O4 has to be able to fail: a wrong expected encoding, a mutant that is in fact the
// valid JSON, and a mutation that names the wrong path are each reported.
func TestWireOracleRejectsAWrongEncoding(t *testing.T) {
	p := firstWireProgram(t, "an edited payload union", func(f wireForms) bool { return f.payloadUnion && f.wrongTag && f.missingField })
	tamper := func(change func(*WSample)) *Program {
		q := p.Clone()
		w := *p.Wire
		w.Samples = append([]WSample(nil), p.Wire.Samples...)
		for i := range w.Samples {
			w.Samples[i].Mutations = append([]WMutation(nil), w.Samples[i].Mutations...)
		}
		q.Wire = &w
		change(&w.Samples[0])
		return q
	}
	cases := []struct {
		name   string
		change func(*WSample)
		class  string
	}{
		{"expected JSON has an extra key", func(s *WSample) { s.Expected = s.Expected[:len(s.Expected)-1] + `,"extra":1}` }, classWireEncode},
		{"expected JSON is another value", func(s *WSample) { s.Expected = `{}` }, classWireEncode},
		{"a mutant is the valid JSON", func(s *WSample) {
			s.Mutations = append([]WMutation{{Kind: "wrong-type", JSON: s.Expected, Path: "$"}}, s.Mutations...)
		}, classWireAccept},
		{"a mutant names another path", func(s *WSample) {
			s.Mutations = append([]WMutation{{Kind: "wrong-tag", JSON: `{"_tag":"Nope"}`, Path: "$.nowhere"}}, s.Mutations...)
		}, classWireReject},
	}
	if got := checkWire(p); got.Class != classOK {
		t.Fatalf("the untouched program gives %s: %s", got.Class, got.Detail)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := checkWire(tamper(c.change)); got.Class != c.class {
				t.Fatalf("got %s (%s), want %s", got.Class, got.Detail, c.class)
			}
		})
	}
}

// hasMutualReference reports whether two different declarations each reach the other
// through their fields.
func hasMutualReference(w *Wire) bool {
	refs := map[string][]string{}
	var names func(t WType) []string
	names = func(t WType) []string {
		switch t.Kind {
		case WArray, WOption:
			return names(*t.Elem)
		case WRecord:
			var out []string
			for _, f := range t.Fields {
				out = append(out, names(f.Type)...)
			}
			return out
		case WNamed:
			return []string{t.Name}
		}
		return nil
	}
	for _, d := range w.Decls {
		for _, f := range d.Record {
			refs[d.Name] = append(refs[d.Name], names(f.Type)...)
		}
		for _, c := range d.Ctors {
			for _, f := range c.Fields {
				refs[d.Name] = append(refs[d.Name], names(f.Type)...)
			}
		}
	}
	reaches := func(from, to string) bool {
		seen := map[string]bool{}
		var walk func(string) bool
		walk = func(n string) bool {
			for _, next := range refs[n] {
				if next == to || !seen[next] && next != n && func() bool { seen[next] = true; return walk(next) }() {
					return true
				}
			}
			return false
		}
		return walk(from)
	}
	for _, a := range w.Decls {
		for _, b := range w.Decls {
			if a.Name != b.Name && reaches(a.Name, b.Name) && reaches(b.Name, a.Name) {
				return true
			}
		}
	}
	return false
}
