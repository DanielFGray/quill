package program_test

import (
	"os"
	"strings"
	"testing"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

func TestProtocolsProgramChecksAndRecordsDictionaryChoices(t *testing.T) {
	source, err := os.ReadFile("protocols/core.quill")
	if err != nil {
		t.Fatal(err)
	}
	file, parseDiagnostics := syntax.Parse("protocols/core.quill", string(source))
	if len(parseDiagnostics) != 0 {
		t.Fatalf("parse diagnostics: %v", parseDiagnostics)
	}
	program, diagnostics := checker.Check(file)
	if len(diagnostics) != 0 {
		var messages []string
		for _, diagnostic := range diagnostics {
			messages = append(messages, diagnostic.Error())
		}
		t.Fatalf("check diagnostics:\n%s", strings.Join(messages, "\n"))
	}
	bindings := map[string]checker.Binding{}
	for _, binding := range program.Bindings {
		bindings[binding.Name] = binding
	}
	for name, protocol := range map[string]string{"sum": "Foldable", "mapThenFold": "Foldable", "sequencePair": "Monad"} {
		binding, ok := bindings[name]
		if !ok {
			t.Fatalf("missing generic binding %s", name)
		}
		found := false
		for _, predicate := range binding.Dictionaries {
			found = found || predicate.Protocol == protocol
		}
		if !found {
			t.Fatalf("%s dictionary parameters = %#v, want %s", name, binding.Dictionaries, protocol)
		}
	}
	if source := findProtocolDictionary(bindings["optionTotal"].Value, "Foldable"); source != "Foldable/Option" {
		t.Fatalf("Option fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["resultTotal"].Value, "Foldable"); source != "Foldable/Result" {
		t.Fatalf("Result fold dictionary = %q", source)
	}
	if source := findProtocolDictionary(bindings["treeTotal"].Value, "Foldable"); source != "Foldable/Tree" {
		t.Fatalf("Tree fold dictionary = %q", source)
	}
	for _, implementation := range program.Implementations {
		if implementation.Protocol == "Show" && strings.HasPrefix(types.Print(implementation.Head), "Result<") {
			if len(implementation.Context) != 2 {
				t.Fatalf("Result context = %#v", implementation.Context)
			}
			arms := implementation.Methods[0].Value.(*checker.Lambda).Body.(*checker.Match).Arms
			for index, arm := range arms {
				showCall := arm.Body.(*checker.Binary).Left.(*checker.Binary).Right.(*checker.Call)
				source := showCall.Function.Info().Dictionaries[0]
				if parameter, ok := source.(checker.ParameterDictionary); !ok || parameter.Index != index {
					t.Fatalf("Result method context argument %d = %#v", index, source)
				}
			}
		}
		if implementation.Protocol != "Functor" || types.Print(implementation.Head) != "Tree" {
			continue
		}
		for _, method := range implementation.Methods {
			if method.Name == "map" && findProtocolDictionary(method.Value, "Functor") != "Functor/Tree" {
				t.Fatalf("recursive Tree map dictionary = %q", findProtocolDictionary(method.Value, "Functor"))
			}
		}
	}
	constraint := bindings["equalOptions"].Dictionaries
	if len(constraint) != 1 || constraint[0].Protocol != "Eq" || len(constraint[0].Args) != 1 {
		t.Fatalf("equalOptions reduced constraints = %#v", constraint)
	}
	if _, ok := constraint[0].Args[0].(types.Var); !ok {
		t.Fatalf("equalOptions should require Eq<a>, got %s", types.Print(constraint[0].Args[0]))
	}
	use := bindings["nestedDescription"].Value.(*checker.Call).Function
	outer, ok := use.Info().Dictionaries[0].(checker.AppliedImplementationDictionary)
	if !ok || outer.Key != "Show/Option" || len(outer.Arguments) != 1 {
		t.Fatalf("nested Show dictionary = %#v", use.Info().Dictionaries)
	}
	tree, ok := outer.Arguments[0].(checker.AppliedImplementationDictionary)
	if !ok || tree.Key != "Show/Tree" || len(tree.Arguments) != 1 {
		t.Fatalf("Tree context dictionary = %#v", outer.Arguments)
	}
	leaf, ok := tree.Arguments[0].(checker.ImplementationDictionary)
	if !ok || leaf.Key != "Show/string" {
		t.Fatalf("leaf Show dictionary = %#v", tree.Arguments)
	}
	nestedEq := bindings["nestedEqual"].Value.(*checker.Call).Function.Info().Dictionaries[0]
	eqTree, ok := nestedEq.(checker.AppliedImplementationDictionary)
	if !ok || eqTree.Key != "Eq/Tree" || len(eqTree.Arguments) != 1 {
		t.Fatalf("nested equalOptions argument dictionary = %#v", nestedEq)
	}
	if leaf, ok := eqTree.Arguments[0].(checker.ImplementationDictionary); !ok || leaf.Key != "Eq/int" {
		t.Fatalf("nested equality leaf dictionary = %#v", eqTree.Arguments)
	}
}

func findProtocolDictionary(expression checker.Expr, protocol string) string {
	if expression == nil {
		return ""
	}
	for _, source := range expression.Info().Dictionaries {
		if implementation, ok := source.(checker.ImplementationDictionary); ok && strings.HasPrefix(implementation.Key, protocol+"/") {
			return implementation.Key
		}
	}
	switch expression := expression.(type) {
	case *checker.Lambda:
		return findProtocolDictionary(expression.Body, protocol)
	case *checker.Call:
		if found := findProtocolDictionary(expression.Function, protocol); found != "" {
			return found
		}
		for _, argument := range expression.Arguments {
			if found := findProtocolDictionary(argument, protocol); found != "" {
				return found
			}
		}
	case *checker.Construct:
		for _, field := range expression.Fields {
			if found := findProtocolDictionary(field.Value, protocol); found != "" {
				return found
			}
		}
	case *checker.Select:
		return findProtocolDictionary(expression.Value, protocol)
	case *checker.Unary:
		return findProtocolDictionary(expression.Operand, protocol)
	case *checker.Binary:
		if found := findProtocolDictionary(expression.Left, protocol); found != "" {
			return found
		}
		return findProtocolDictionary(expression.Right, protocol)
	case *checker.Match:
		if found := findProtocolDictionary(expression.Value, protocol); found != "" {
			return found
		}
		for _, arm := range expression.Arms {
			if found := findProtocolDictionary(arm.Body, protocol); found != "" {
				return found
			}
		}
	case *checker.Do:
		for _, step := range expression.Steps {
			if found := findProtocolDictionary(step.Value, protocol); found != "" {
				return found
			}
		}
	}
	return ""
}
