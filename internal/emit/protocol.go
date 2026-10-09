package emit

import (
	"encoding/hex"
	"path/filepath"
	"quill/internal/modulepath"
	"sort"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// registerImplementations reserves every dictionary name before any initializer
// emits a reference to one.
func (e *emitter) registerImplementations(implementations []checker.CheckedImplementation) {
	for _, implementation := range implementations {
		key := implementationKey(implementation.Protocol, implementation.Head)
		identity := dictionaryIdentity(implementation.Module, key)
		if _, exists := e.dictionaryNames[identity]; !exists {
			e.dictionaryNames[identity] = e.fresh("dict")
		}
	}
}

// emitImplementation writes one checked dictionary at its module dependency
// position. Context-free implementations are objects; contextual ones are
// factories that receive their checked dictionaries first.
func (e *emitter) emitImplementation(implementation checker.CheckedImplementation) {
	key := implementationKey(implementation.Protocol, implementation.Head)
	name := e.dictionaryNames[dictionaryIdentity(implementation.Module, key)]
	contextParams := make([]string, len(implementation.Context))
	for i := range contextParams {
		contextParams[i] = e.fresh("context")
	}
	oldParams := e.dictionaryParams
	e.dictionaryParams = contextParams
	if len(contextParams) > 0 {
		e.f("const %s = (%s) => (", name, strings.Join(contextParams, ", "))
	} else {
		e.f("const %s = ", name)
	}
	e.str("{")
	for _, method := range implementation.Methods {
		var statements []string
		value := e.jsWith(method.Value, &statements)
		if _, lambda := method.Value.(*checker.Lambda); lambda {
			e.f(" %s: %s,", method.Name, value)
			continue
		}
		if len(statements) == 0 {
			e.f(" %s: %s,", method.Name, value)
			continue
		}
		e.f(" %s: (() => { ", method.Name)
		for _, statement := range statements {
			e.f("%s ", statement)
		}
		e.f("return %s; })(),", value)
	}
	if len(implementation.Superclasses) > 0 {
		e.str(" super: {")
		for i, superclass := range implementation.Superclasses {
			protocol, ok := dictionaryProtocol(superclass, implementation.Context)
			if !ok {
				refuse("a superclass dictionary has no protocol name")
			}
			e.f(" %s: ", protocol)
			e.write(e.dictionaryValue(superclass))
			if i+1 < len(implementation.Superclasses) {
				e.str(",")
			}
		}
		e.str(" },")
	}
	if len(contextParams) > 0 {
		e.str(" });")
	} else {
		e.str(" };")
	}
	e.f("\nexport { %s as %s };\n", name, dictionaryExportName(implementation.Module, key))
	e.dictionaryParams = oldParams
}

func dictionaryDependencies(source checker.DictionaryArgument) []string {
	var keys []string
	var visit func(checker.DictionaryArgument)
	visit = func(argument checker.DictionaryArgument) {
		switch argument := argument.(type) {
		case checker.ImplementationDictionary:
			keys = append(keys, dictionaryIdentity(argument.Module, argument.Key))
		case checker.AppliedImplementationDictionary:
			keys = append(keys, dictionaryIdentity(argument.Module, argument.Key))
			for _, nested := range argument.Arguments {
				visit(nested)
			}
		}
	}
	visit(source)
	return keys
}

func implementationKey(protocol string, head types.Type) string {
	name, ok := typeConstructor(head)
	if !ok {
		refuse("a checked protocol implementation has no constructor head")
	}
	return protocol + "/" + name
}

func typeConstructor(head types.Type) (string, bool) {
	switch head := head.(type) {
	case types.Apply:
		return head.Con.Name, true
	case types.Primitive:
		return types.Print(head), true
	default:
		return "", false
	}
}

func dictionaryProtocol(source checker.DictionaryArgument, context []types.Predicate) (string, bool) {
	switch source := source.(type) {
	case checker.ImplementationDictionary:
		return protocolInKey(source.Key)
	case checker.AppliedImplementationDictionary:
		return protocolInKey(source.Key)
	case checker.ParameterDictionary:
		if source.Index >= 0 && source.Index < len(context) {
			return context[source.Index].Protocol, true
		}
	case checker.ProjectionDictionary:
		if len(source.Path) > 0 {
			return source.Path[len(source.Path)-1], true
		}
	}
	return "", false
}

func protocolInKey(key string) (string, bool) {
	if slash := strings.IndexByte(key, '/'); slash > 0 {
		return key[:slash], true
	}
	return "", false
}

func (e *emitter) dictionaryValue(source checker.DictionaryArgument) string {
	switch source := source.(type) {
	case checker.ImplementationDictionary:
		return e.dictionaryReference(source.Module, source.Key)
	case checker.AppliedImplementationDictionary:
		name := e.dictionaryReference(source.Module, source.Key)
		arguments := make([]string, len(source.Arguments))
		for i, argument := range source.Arguments {
			arguments[i] = e.dictionaryValue(argument)
		}
		return name + "(" + strings.Join(arguments, ", ") + ")"
	case checker.ParameterDictionary:
		if source.Index < 0 || source.Index >= len(e.dictionaryParams) {
			refuse("dictionary parameter %d is outside the active binding", source.Index)
		}
		return e.dictionaryParams[source.Index]
	case checker.ProjectionDictionary:
		if source.Index < 0 || source.Index >= len(e.dictionaryParams) {
			refuse("superclass dictionary parameter %d is outside the active binding", source.Index)
		}
		value := e.dictionaryParams[source.Index]
		for _, protocol := range source.Path {
			value += ".super." + protocol
		}
		return value
	default:
		refuse("unknown checked dictionary argument")
		return ""
	}
}

func dictionaryIdentity(module, key string) string { return module + "\x00" + key }

// Export names encode both parts of a dictionary identity so the owning module
// and every importer derive the same collision-free ES export name.
func dictionaryExportName(module, key string) string {
	return "__quill_dictionary_" + hex.EncodeToString([]byte(dictionaryIdentity(module, key)))
}

func (e *emitter) dictionaryReference(module, key string) string {
	identity := dictionaryIdentity(module, key)
	if name, ok := e.dictionaryNames[identity]; ok {
		return name
	}
	if module == "" || module == e.modulePath {
		refuse("the checked implementation dictionary is not emitted: %s", key)
	}
	if imported, ok := e.dictionaryImports[identity]; ok {
		return imported.local
	}
	local := e.fresh("dictimport")
	e.dictionaryImports[identity] = dictionaryImport{module: module, key: key, local: local}
	return local
}

func (e *emitter) emitDictionaryImports() {
	byModule := map[string][]dictionaryImport{}
	for _, imported := range e.dictionaryImports {
		byModule[imported.module] = append(byModule[imported.module], imported)
	}
	modules := make([]string, 0, len(byModule))
	for module := range byModule {
		modules = append(modules, module)
	}
	sort.Strings(modules)
	for _, module := range modules {
		imports := byModule[module]
		sort.Slice(imports, func(i, j int) bool { return imports[i].key < imports[j].key })
		parts := make([]string, len(imports))
		for i, imported := range imports {
			parts[i] = dictionaryExportName(module, imported.key) + " as " + imported.local
		}
		e.f("import { %s } from %s;\n", strings.Join(parts, ", "), strconv.Quote(e.moduleSpecifier(module)))
	}
}

func (e *emitter) moduleSpecifier(module string) string {
	target := modulepath.Stem(module) + ".js"
	if e.modulePath == "" || filepath.IsAbs(target) || filepath.IsAbs(e.modulePath) {
		return target
	}
	from := filepath.Dir(e.modulePath)
	relative, err := filepath.Rel(from, target)
	if err != nil {
		return target
	}
	relative = filepath.ToSlash(relative)
	if !strings.HasPrefix(relative, "./") && !strings.HasPrefix(relative, "../") {
		relative = "./" + relative
	}
	return relative
}
