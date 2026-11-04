package emit

import (
	"sort"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

// specialiseOperators substitutes primitive operator dictionaries within one
// module. Discovery follows the bodies that will be emitted, so recursive and
// transitive uses see the same substitutions as their callers.
func specialiseOperators(program *checker.Program) *checker.Program {
	s := &operatorSpecialiser{functions: map[string]*specialisedFunction{}, u: types.New(types.Checked)}
	for _, bind := range program.Bindings {
		if bind.Imported || bind.Value == nil || len(bind.Dictionaries) == 0 {
			continue
		}
		s.functions[bind.Name] = &specialisedFunction{binding: bind, variants: map[string]*operatorVariant{}}
	}
	// Unreferenced functions remain available to the host. Public functions also
	// retain their generic calling convention for other modules.
	for _, bind := range program.Bindings {
		if f := s.functions[bind.Name]; f != nil && bind.Public {
			s.require(f, nil)
		}
	}
	visitProgramExpressions(program, func(x checker.Expr) {
		for _, f := range s.functions {
			if x == f.binding.Value || (f.binding.Clause != nil && x == f.binding.Clause.Test) {
				return
			}
		}
		s.rewrite(x, nil, nil)
	})
	for i := 0; i < len(s.pending); i++ {
		request := s.pending[i]
		s.rewrite(request.function.binding.Value, request.function.binding.Dictionaries, request.variant.choices)
		s.rewriteClause(request.function.binding.Clause, request.function.binding.Dictionaries, request.variant.choices)
	}
	processed := len(s.pending)
	for _, bind := range program.Bindings {
		if f := s.functions[bind.Name]; f != nil && !f.generic && len(f.variants) == 0 {
			s.require(f, nil)
		}
	}
	for i := processed; i < len(s.pending); i++ {
		request := s.pending[i]
		s.rewrite(request.function.binding.Value, request.function.binding.Dictionaries, request.variant.choices)
		s.rewriteClause(request.function.binding.Clause, request.function.binding.Dictionaries, request.variant.choices)
	}
	for _, bind := range program.Bindings {
		f := s.functions[bind.Name]
		if f == nil {
			continue
		}
		keys := make([]string, 0, len(f.variants))
		for key := range f.variants {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			v := f.variants[key]
			v.name = bind.Name + "$" + key
			if !f.generic && len(keys) == 1 && !bind.Public {
				v.name = bind.Name
			}
		}
	}
	out := *program
	out.Bindings = nil
	names := map[string][]string{}
	for _, bind := range program.Bindings {
		f := s.functions[bind.Name]
		if f == nil {
			bind.Value = s.rewrite(bind.Value, nil, nil)
			bind.Clause = s.rewriteClause(bind.Clause, nil, nil)
			out.Bindings = append(out.Bindings, bind)
			names[bind.Name] = []string{bind.Name}
			continue
		}
		if f.generic {
			generic := bind
			generic.Value = s.rewrite(bind.Value, bind.Dictionaries, nil)
			generic.Clause = s.rewriteClause(bind.Clause, bind.Dictionaries, nil)
			out.Bindings = append(out.Bindings, generic)
			names[bind.Name] = append(names[bind.Name], bind.Name)
		}
		keys := make([]string, 0, len(f.variants))
		for key := range f.variants {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		for _, key := range keys {
			v := f.variants[key]
			copy := bind
			copy.Name = v.name
			copy.Public = false
			copy.Value = s.rewrite(bind.Value, bind.Dictionaries, v.choices)
			copy.Clause = s.rewriteClause(bind.Clause, bind.Dictionaries, v.choices)
			replacements := operatorTypeSubstitutions(bind.Dictionaries, v.choices)
			copy.Type = s.u.Substitute(bind.Type, replacements)
			copy.Dictionaries = nil
			for i, pred := range bind.Dictionaries {
				if v.choices[i] == nil {
					pred.Args = append([]types.Type(nil), pred.Args...)
					for j := range pred.Args {
						pred.Args[j] = s.u.Substitute(pred.Args[j], replacements)
					}
					copy.Dictionaries = append(copy.Dictionaries, pred)
				}
			}
			out.Bindings = append(out.Bindings, copy)
			names[bind.Name] = append(names[bind.Name], copy.Name)
		}
	}
	out.Order = make([][]string, len(program.Order))
	out.BoundedGroups = map[string]bool{}
	for i, group := range program.Order {
		for _, name := range group {
			if replacements, ok := names[name]; ok {
				out.Order[i] = append(out.Order[i], replacements...)
			} else {
				out.Order[i] = append(out.Order[i], name)
			}
		}
	}
	for name := range program.BoundedGroups {
		for _, replacement := range names[name] {
			out.BoundedGroups[replacement] = true
		}
	}
	if program.Main != nil {
		main := *program.Main
		main.Value = s.rewrite(main.Value, nil, nil)
		out.Main = &main
	}
	out.Tests = append([]checker.Test(nil), program.Tests...)
	for i := range out.Tests {
		out.Tests[i].Value = s.rewrite(out.Tests[i].Value, nil, nil)
	}
	out.Implementations = append([]checker.CheckedImplementation(nil), program.Implementations...)
	for i := range out.Implementations {
		impl := &out.Implementations[i]
		impl.Methods = append([]checker.CheckedMethod(nil), impl.Methods...)
		for j := range impl.Methods {
			impl.Methods[j].Value = s.rewrite(impl.Methods[j].Value, nil, nil)
		}
	}
	out.RefinedTypes = append([]checker.RefinedType(nil), program.RefinedTypes...)
	for i := range out.RefinedTypes {
		out.RefinedTypes[i].Predicate = s.rewrite(out.RefinedTypes[i].Predicate, nil, nil)
	}
	out.DefaultLayers = append([]checker.Layer(nil), program.DefaultLayers...)
	for i := range out.DefaultLayers {
		out.DefaultLayers[i].Value = s.rewrite(out.DefaultLayers[i].Value, nil, nil)
	}
	return &out
}

type operatorSpecialiser struct {
	functions map[string]*specialisedFunction
	pending   []operatorRequest
	// u substitutes into checked types, so it registers no Distinct constraint.
	u *types.Unifier
}
type specialisedFunction struct {
	binding  checker.Binding
	generic  bool
	variants map[string]*operatorVariant
}
type operatorVariant struct {
	choices []checker.DictionaryArgument
	name    string
}
type operatorRequest struct {
	function *specialisedFunction
	variant  *operatorVariant
}

func (s *operatorSpecialiser) require(f *specialisedFunction, sources []checker.DictionaryArgument) *operatorVariant {
	choices := make([]checker.DictionaryArgument, len(f.binding.Dictionaries))
	parts := make([]string, len(choices))
	count := 0
	for i := range choices {
		parts[i] = "kept"
		if i < len(sources) {
			if key, ok := primitiveOperatorKey(sources[i]); ok {
				choices[i] = sources[i]
				parts[i] = strings.ToLower(key.Constructors()[0].Name)
				count++
			}
		}
	}
	if count == 0 {
		if !f.generic {
			f.generic = true
			s.pending = append(s.pending, operatorRequest{f, &operatorVariant{}})
		}
		return nil
	}
	key := strings.Join(parts, "$")
	if v := f.variants[key]; v != nil {
		return v
	}
	v := &operatorVariant{choices: choices}
	f.variants[key] = v
	s.pending = append(s.pending, operatorRequest{f, v})
	return v
}

func (s *operatorSpecialiser) rewrite(x checker.Expr, predicates []types.Predicate, choices []checker.DictionaryArgument) checker.Expr {
	replacements := operatorTypeSubstitutions(predicates, choices)
	env := &renameEnv{}
	env.rewrite = func(x checker.Expr, scope *renameEnv) checker.Expr {
		info := x.Info()
		if len(replacements) > 0 {
			qualified := s.u.SubstituteQualified(types.Qualified{Type: info.Type, Predicates: info.Predicates}, replacements)
			info.Type, info.Predicates = qualified.Type, qualified.Predicates
		}
		info.Dictionaries = substituteOperatorArguments(info.Dictionaries, choices)
		if n, ok := x.(*checker.Name); ok {
			if _, local := scope.lookup(n.Text); !local {
				if f := s.functions[n.Text]; f != nil {
					if v := s.require(f, info.Dictionaries); v != nil && v.name != "" {
						n.Text = v.name
						kept := make([]checker.DictionaryArgument, 0, len(info.Dictionaries))
						var predicates []types.Predicate
						for i, argument := range info.Dictionaries {
							if v.choices[i] == nil {
								kept = append(kept, argument)
								if i < len(info.Predicates) {
									predicates = append(predicates, info.Predicates[i])
								}
							}
						}
						info.Dictionaries, info.Predicates = kept, predicates
					}
				}
			}
		}
		if call, ok := x.(*checker.Call); ok {
			if method, ok := call.Function.(*checker.Select); ok {
				if lowered := primitiveMethodExpression(method, call.Arguments); lowered != nil {
					return lowered
				}
			}
		}
		return x
	}
	return renameExpr(x, env, map[string]bool{}, func(name string) string { return name })
}

func substituteOperatorArguments(arguments, choices []checker.DictionaryArgument) []checker.DictionaryArgument {
	out := make([]checker.DictionaryArgument, len(arguments))
	for i, argument := range arguments {
		switch a := argument.(type) {
		case checker.ParameterDictionary:
			if a.Index < len(choices) {
				if choices[a.Index] != nil {
					out[i] = choices[a.Index]
					continue
				}
				original := a.Index
				for j := 0; j < original; j++ {
					if choices[j] != nil {
						a.Index--
					}
				}
			}
			out[i] = a
		case checker.ProjectionDictionary:
			original := a.Index
			for j := 0; j < original && j < len(choices); j++ {
				if choices[j] != nil {
					a.Index--
				}
			}
			out[i] = a
		case checker.AppliedImplementationDictionary:
			a.Arguments = substituteOperatorArguments(a.Arguments, choices)
			out[i] = a
		default:
			out[i] = argument
		}
	}
	return out
}

func operatorTypeSubstitutions(predicates []types.Predicate, choices []checker.DictionaryArgument) map[string]types.Type {
	out := map[string]types.Type{}
	for i, choice := range choices {
		key, ok := primitiveOperatorKey(choice)
		if !ok || i >= len(predicates) {
			continue
		}
		for _, argument := range predicates[i].Args {
			v, ok := argument.(types.Var)
			if !ok {
				continue
			}
			switch key.Constructors()[0].Name {
			case "int":
				out[v.Name] = types.Int
			case "float":
				out[v.Name] = types.Float
			case "string":
				out[v.Name] = types.String
			case "Array":
				out[v.Name] = types.ArrayOf(types.Var{Name: v.Name + ".element"})
			}
		}
	}
	return out
}

func primitiveOperatorKey(argument checker.DictionaryArgument) (checker.ImplementationKey, bool) {
	var key checker.ImplementationKey
	switch a := argument.(type) {
	case checker.ImplementationDictionary:
		key = a.Key
	case checker.AppliedImplementationDictionary:
		key = a.Key
	default:
		return key, false
	}
	if _, ok := ordPrimitiveDictionary(key); ok {
		return key, true
	}
	_, ok := operatorPrimitiveDictionary(key)
	return key, ok
}

func visitProgramExpressions(program *checker.Program, visit func(checker.Expr)) {
	for _, bind := range program.Bindings {
		if !bind.Imported {
			visit(bind.Value)
			if bind.Clause != nil && bind.Clause.Test != nil {
				visit(bind.Clause.Test)
			}
		}
	}
	if program.Main != nil {
		visit(program.Main.Value)
	}
	for _, test := range program.Tests {
		visit(test.Value)
	}
	for _, implementation := range program.Implementations {
		for _, method := range implementation.Methods {
			visit(method.Value)
		}
	}
	for _, refined := range program.RefinedTypes {
		visit(refined.Predicate)
	}
	for _, layer := range program.DefaultLayers {
		visit(layer.Value)
	}
}

// primitiveMethodExpression gives explicit protocol methods the same lowering
// as operator syntax, including the integer checks and JavaScript precedence.
func primitiveMethodExpression(method *checker.Select, arguments []checker.Expr) checker.Expr {
	if method.Protocol == "" || len(method.Dictionaries) != 1 {
		return nil
	}
	if _, ok := primitiveOperatorKey(method.Dictionaries[0]); !ok {
		return nil
	}
	function, ok := method.Type.(types.Func)
	if !ok || len(arguments) != len(function.Parameters()) {
		return nil
	}
	info := checker.ExprInfo{Span: method.Span, Type: function.Result()}
	if method.Field == "neg" && len(arguments) == 1 {
		return &checker.Unary{ExprInfo: info, Operator: syntax.Minus, Operand: arguments[0]}
	}
	if len(arguments) != 2 {
		return nil
	}
	var operator syntax.Kind
	switch method.Field {
	case "add":
		operator = syntax.Plus
	case "sub":
		operator = syntax.Minus
	case "mul":
		operator = syntax.Star
	case "rem":
		operator = syntax.Percent
	case "div":
		operator = syntax.Slash
	case "append":
		operator = syntax.Concat
	case "lt":
		operator = syntax.Less
	case "le":
		operator = syntax.LessEqual
	default:
		return nil
	}
	return &checker.Binary{ExprInfo: info, Operator: operator, Left: arguments[0], Right: arguments[1]}
}

func primitiveMethodValue(method *checker.Select) *checker.Lambda {
	if method.Protocol == "" || len(method.Dictionaries) != 1 {
		return nil
	}
	if _, ok := primitiveOperatorKey(method.Dictionaries[0]); !ok {
		return nil
	}
	function, ok := method.Type.(types.Func)
	if !ok {
		return nil
	}
	params := []string{"$left", "$right"}
	params = params[:len(function.Parameters())]
	args := make([]checker.Expr, len(params))
	for i, name := range params {
		args[i] = &checker.Name{ExprInfo: checker.ExprInfo{Type: function.Parameters()[i]}, Text: name}
	}
	body := primitiveMethodExpression(method, args)
	if body == nil {
		return nil
	}
	return &checker.Lambda{ExprInfo: method.ExprInfo, Parameters: params, Body: body}
}

// rewriteClause is clause with its test rewritten as a binding's body is: the
// dictionaries the test uses follow the same choices (design.md#checked-run).
func (s *operatorSpecialiser) rewriteClause(clause *checker.CheckedClause, predicates []types.Predicate, choices []checker.DictionaryArgument) *checker.CheckedClause {
	if clause == nil || clause.Test == nil {
		return clause
	}
	rewritten := *clause
	rewritten.Test = s.rewrite(clause.Test, predicates, choices)
	return &rewritten
}
