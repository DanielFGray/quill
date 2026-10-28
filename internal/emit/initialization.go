package emit

import (
	"fmt"
	"sort"
	"strings"

	"quill/internal/checker"
	"quill/internal/syntax"
	"quill/internal/types"
)

type initializer struct {
	key            string
	bindings       []string
	implementation *checker.CheckedImplementation
	dependencies   []string
}

// initializerOrder combines checked binding groups and dictionaries in one
// dependency order. A dictionary method is initialized with its object, so its
// eager references must already exist. Calls through a selected protocol method
// also depend on that method body's free module values.
func (e *emitter) initializerOrder(program *checker.Program, bindings map[string]checker.Binding) []initializer {
	items := map[string]*initializer{}
	bindingItem := map[string]string{}
	implementations := map[string]checker.CheckedImplementation{}
	for i := range program.Implementations {
		implementation := program.Implementations[i]
		key := dictionaryIdentity(implementation.Module, implementation.Key)
		implementations[key] = implementation
		items[key] = &initializer{key: key, implementation: &implementation}
	}
	for _, group := range program.Order {
		var names []string
		for _, name := range group {
			if binding, ok := bindings[name]; ok && binding.Value != nil {
				names = append(names, name)
			}
		}
		if len(names) == 0 {
			continue
		}
		key := "binding:" + names[0]
		items[key] = &initializer{key: key, bindings: names}
		for _, name := range names {
			bindingItem[name] = key
		}
	}
	// Main and any checked binding omitted from Order still need an initializer
	// node. Preserve the program's declaration order for these nodes.
	for _, binding := range program.Bindings {
		if binding.Value == nil || binding.Imported || bindingItem[binding.Name] != "" {
			continue
		}
		key := "binding:" + binding.Name
		items[key] = &initializer{key: key, bindings: []string{binding.Name}}
		bindingItem[binding.Name] = key
	}
	if program.Main != nil && bindingItem["main"] == "" {
		key := "binding:main"
		items[key] = &initializer{key: key, bindings: []string{"main"}}
		bindingItem["main"] = key
	}

	addBindingDependency := func(item *initializer, name string) {
		if dependency := bindingItem[name]; dependency != "" && dependency != item.key {
			item.dependencies = append(item.dependencies, dependency)
		}
	}
	// A derived body names the dictionaries of its fields' declared types, but only
	// inside its functions, which run after every dictionary exists. Defining a derived
	// dictionary therefore needs none of them, and types that derive and refer to each
	// other are not a cycle. Code that RUNS a derived function while the module
	// initializes does need the whole set the function can reach, so a dependency on a
	// derived dictionary also depends on that set.
	var addDictionaryDependency func(item *initializer, source checker.DictionaryArgument)
	var addReached func(item *initializer, identity string, seen map[string]bool)
	addReached = func(item *initializer, identity string, seen map[string]bool) {
		if seen[identity] || items[identity] == nil {
			return
		}
		seen[identity] = true
		if identity != item.key {
			item.dependencies = append(item.dependencies, identity)
		}
		dependency := items[identity].implementation
		if dependency == nil || dependency.Derived == nil {
			return
		}
		for _, named := range derivedNamedTypes(dependency.Derived.Shape) {
			if module, key, ok := derivedDictionaryKey(dependency.Key.Protocol, named); ok {
				addReached(item, dictionaryIdentity(module, key), seen)
			}
		}
	}
	addDictionaryDependency = func(item *initializer, source checker.DictionaryArgument) {
		for _, dependency := range dictionaryDependencies(source) {
			addReached(item, dependency, map[string]bool{})
		}
	}
	addExecutedDictionaries := func(owner *initializer, body checker.Expr) {
		for {
			lambda, ok := body.(*checker.Lambda)
			if !ok {
				break
			}
			body = lambda.Body
		}
		checker.WalkEager(body, func(expr checker.Expr, scope *checker.Scope) bool {
			for _, source := range expr.Info().Dictionaries {
				addDictionaryDependency(owner, source)
			}
			return true
		})
	}
	var addCalledBindingDependencies func(*initializer, string, map[string]bool)
	addCalledBindingDependencies = func(owner *initializer, name string, seen map[string]bool) {
		binding, ok := bindings[name]
		if !ok || binding.Value == nil || seen[name] {
			return
		}
		seen[name] = true
		addBindingDependency(owner, name)
		for free := range checker.FreeNames(binding.Value, nil) {
			addBindingDependency(owner, free)
			if called, exists := bindings[free]; exists && called.Value != nil && arrowArity(called.Type) > 0 {
				addCalledBindingDependencies(owner, free, seen)
			}
		}
		addExecutedDictionaries(owner, binding.Value)
	}
	for _, item := range items {
		if item.implementation != nil {
			implementation := *item.implementation
			for _, superclass := range implementation.Superclasses {
				addDictionaryDependency(item, superclass)
			}
			// A derived implementation has no methods to scan. Its functions name the
			// dictionaries of its fields' declared types only inside their bodies, which run
			// after every dictionary exists, so a derived body adds no dependency and
			// types that derive and refer to each other are not a cycle.
			for _, method := range implementation.Methods {
				if _, deferred := method.Value.(*checker.Lambda); deferred {
					continue
				}
				checker.WalkEager(method.Value, func(expr checker.Expr, scope *checker.Scope) bool {
					if value, ok := expr.(*checker.Name); ok && !scope.Shadowed(value.Text) {
						addBindingDependency(item, value.Text)
					}
					for _, source := range expr.Info().Dictionaries {
						addDictionaryDependency(item, source)
					}
					return true
				})
			}
			continue
		}
		for _, name := range item.bindings {
			binding := bindings[name]
			checker.WalkEager(binding.Value, func(expr checker.Expr, scope *checker.Scope) bool {
				if value, ok := expr.(*checker.Name); ok && !scope.Shadowed(value.Text) {
					addBindingDependency(item, value.Text)
				}
				for _, source := range expr.Info().Dictionaries {
					addDictionaryDependency(item, source)
				}
				call, ok := expr.(*checker.Call)
				if !ok {
					return true
				}
				if function, ok := call.Function.(*checker.Name); ok && !scope.Shadowed(function.Text) {
					addCalledBindingDependencies(item, function.Text, map[string]bool{})
				}
				selection, ok := call.Function.(*checker.Select)
				if !ok || selection.Protocol == "" || len(selection.Info().Dictionaries) == 0 {
					return true
				}
				source := selection.Info().Dictionaries[0]
				for _, identity := range dictionaryDependencies(source) {
					implementation, ok := implementations[identity]
					if !ok {
						continue
					}
					for _, method := range implementation.Methods {
						if method.Name != selection.Field {
							continue
						}
						addExecutedDictionaries(item, method.Value)
						for free := range checker.FreeNames(method.Value, nil) {
							addCalledBindingDependencies(item, free, map[string]bool{})
						}
					}
				}
				return true
			})
		}
	}
	for _, item := range items {
		sort.Strings(item.dependencies)
		item.dependencies = compact(item.dependencies)
	}

	var ordered []initializer
	colors := map[string]uint8{}
	var active, cycle []string
	var visit func(string) error
	visit = func(key string) error {
		switch colors[key] {
		case 2:
			return nil
		case 1:
			start := 0
			for active[start] != key {
				start++
			}
			cycle = append(append([]string(nil), active[start:]...), key)
			return fmt.Errorf("initializer dependency cycle")
		}
		colors[key] = 1
		active = append(active, key)
		for _, dependency := range items[key].dependencies {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		active = active[:len(active)-1]
		colors[key] = 2
		ordered = append(ordered, *items[key])
		return nil
	}
	var roots []string
	for _, group := range program.Order {
		for _, name := range group {
			if key := bindingItem[name]; key != "" {
				roots = append(roots, key)
			}
		}
	}
	for _, binding := range program.Bindings {
		if key := bindingItem[binding.Name]; key != "" {
			roots = append(roots, key)
		}
	}
	for i := range program.Implementations {
		key := dictionaryIdentity(program.Implementations[i].Module, program.Implementations[i].Key)
		roots = append(roots, key)
	}
	if bindingItem["main"] != "" {
		roots = append(roots, bindingItem["main"])
	}
	for _, key := range roots {
		if err := visit(key); err != nil {
			members := make([]string, len(cycle))
			file, span := "", syntax.Span{}
			for i, member := range cycle {
				item := items[member]
				if item.implementation != nil {
					members[i] = fmt.Sprintf("%s<%s>", item.implementation.Key.Protocol.Name, types.Print(item.implementation.Head))
					if file == "" && len(item.implementation.Methods) > 0 {
						span = item.implementation.Methods[0].Value.Info().Span
						file = span.Start.File
					}
					continue
				}
				members[i] = strings.Join(item.bindings, ", ")
				if file == "" && len(item.bindings) > 0 {
					if binding := bindings[item.bindings[0]]; binding.Value != nil {
						span = binding.Value.Info().Span
						file = span.Start.File
					}
				}
			}
			refuseAt(file, span, "%v: %s", err, strings.Join(members, " -> "))
		}
	}
	return ordered
}

func compact(values []string) []string {
	if len(values) < 2 {
		return values
	}
	out := values[:1]
	for _, value := range values[1:] {
		if value != out[len(out)-1] {
			out = append(out, value)
		}
	}
	return out
}
