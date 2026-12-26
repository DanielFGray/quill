package emit

import (
	"encoding/hex"
	"quill/internal/modulepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"quill/internal/checker"
	"quill/internal/types"
)

// dictionaryContract is the host contract of a constrained export, written
// above it in the emitted module. A constrained function is genuinely
// polymorphic, so no plain-arity wrapper can stand for it: a JavaScript
// caller passes one dictionary per constraint first, in the order the
// constraints are listed here, then the parameters
// (design.md#js-callers-get-plain-functions). A dictionary is a record of
// the protocol's methods. An unconstrained export needs no contract and
// gets none.
func dictionaryContract(name string, dictionaries []types.Predicate) string {
	if len(dictionaries) == 0 {
		return ""
	}
	constraints := make([]string, len(dictionaries))
	for i, predicate := range dictionaries {
		arguments := make([]string, len(predicate.Args))
		for j, argument := range predicate.Args {
			arguments[j] = types.Print(argument)
		}
		constraints[i] = predicate.Protocol + "<" + strings.Join(arguments, ", ") + ">"
	}
	// The checker's internal variable names (a1, t20) say nothing to a host
	// reader; the contract renames them a, b, ... in order of appearance.
	renamed := map[string]string{}
	joined := internalVariable.ReplaceAllStringFunc(strings.Join(constraints, ", "), func(name string) string {
		if short, ok := renamed[name]; ok {
			return short
		}
		short := string(rune('a' + len(renamed)))
		renamed[name] = short
		return short
	})
	noun := "dictionary argument"
	if len(dictionaries) > 1 {
		noun = "dictionary arguments"
	}
	return "// Host contract: " + name + " takes " + strconv.Itoa(len(dictionaries)) + " " + noun +
		" before its parameters: " + joined +
		". Each dictionary is a record of the protocol's methods.\n"
}

var internalVariable = regexp.MustCompile(`\b[a-z]+[0-9]+\b`)

// registerImplementations reserves every dictionary name before any initializer
// emits a reference to one.
func (e *emitter) registerImplementations(implementations []checker.CheckedImplementation) {
	for _, implementation := range implementations {
		key := implementation.Key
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
	key := implementation.Key
	name := e.dictionaryNames[dictionaryIdentity(implementation.Module, key)]
	if implementation.Derived != nil {
		switch key.Protocol {
		case checker.PreludeEncodeDeclID:
			e.emitDerivedEncode(implementation, name)
		case checker.PreludeDecodeDeclID:
			e.emitDerivedDecode(implementation, name)
		default:
			refuse("derive: %s has no derived body", key.Protocol.Name)
		}
		return
	}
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
	// A checked build adds the facts, so a generic function's check of an opaque fact
	// reaches the implementation's definition (design.md#checked-run).
	if e.checked {
		for _, fact := range implementation.Facts {
			e.f(" %s,", e.factMember(key.String(), fact))
		}
	}
	// A context-free Decode dictionary also carries the three parts a derived type calls,
	// so a derived decoder reads this dictionary the same way it reads its own.
	if key.Protocol == checker.PreludeDecodeDeclID && len(contextParams) == 0 {
		e.writeDecodeAdapters(name)
	}
	if len(implementation.Superclasses) > 0 {
		e.str(" super: {")
		for i, superclass := range implementation.Superclasses {
			protocol, ok := dictionaryProtocol(superclass, implementation.Context)
			if !ok {
				refuse("a superclass dictionary has no protocol name")
			}
			e.f(" %s: ", strconv.Quote(protocol.String()))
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

func dictionaryProtocol(source checker.DictionaryArgument, context []types.Predicate) (checker.DeclarationID, bool) {
	switch source := source.(type) {
	case checker.ImplementationDictionary:
		return source.Key.Protocol, true
	case checker.AppliedImplementationDictionary:
		return source.Key.Protocol, true
	case checker.ParameterDictionary:
		if source.Index >= 0 && source.Index < len(context) {
			return checker.DeclarationID{Module: context[source.Index].Module, Name: context[source.Index].Protocol}, true
		}
	case checker.ProjectionDictionary:
		if len(source.Path) > 0 {
			return source.Path[len(source.Path)-1], true
		}
	case checker.GatherRecordDictionary:
		return checker.CoreGatherDeclarationID, true
	}
	return checker.DeclarationID{}, false
}

func (e *emitter) dictionaryValue(source checker.DictionaryArgument) string {
	switch source := source.(type) {
	case checker.ImplementationDictionary:
		if text, ok := ordPrimitiveDictionary(source.Key); ok {
			return text
		}
		if text, ok := e.operatorDictionary(source.Key); ok {
			return e.withPrimitiveFacts(text, source.Key)
		}
		return e.dictionaryReference(source.Module, source.Key)
	case checker.AppliedImplementationDictionary:
		if text, ok := e.operatorDictionary(source.Key); ok {
			return e.withPrimitiveFacts(text, source.Key)
		}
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
			value += ".super[" + strconv.Quote(protocol.String()) + "]"
		}
		return value
	case checker.GatherRecordDictionary:
		// Compiler-owned evidence: native All under Inherit reconstructs record
		// labels from the input object (design.md#all-over-records).
		return "({ gather: (effects) => " + e.use("All") + "(" + e.use("Inherit") + ", effects) })"
	default:
		refuse("unknown checked dictionary argument")
		return ""
	}
}

func dictionaryIdentity(module string, key checker.ImplementationKey) string {
	return module + "\x00" + key.String()
}

// ordPrimitiveDictionary is the inline Ord dictionary for int, float and string.
// Those instances are not module bindings: a direct comparison emits the plain
// operator, and a generic use that needs a dictionary gets this object
// (design.md#ord).
func ordPrimitiveDictionary(key checker.ImplementationKey) (string, bool) {
	if key.Protocol != checker.CoreOrdDeclarationID || len(key.Constructors()) != 1 || key.Constructors()[0].Module != checker.CoreOrdDeclarationID.Module {
		return "", false
	}
	switch key.Constructors()[0].Name {
	case "int", "float", "string":
		return "({ lt: (a, b) => a < b, le: (a, b) => a <= b })", true
	}
	return "", false
}

// operatorPrimitiveDictionary is the inline dictionary for the core arithmetic
// and Append instances. Those instances are not module bindings: a direct use
// emits the plain operator, and a generic use that needs a dictionary gets this
// object (design.md#operator-protocols).
func operatorPrimitiveDictionary(key checker.ImplementationKey) (string, bool) {
	constructors := key.Constructors()
	if len(constructors) == 0 || constructors[0].Module != checker.CoreOrdDeclarationID.Module {
		return "", false
	}
	if key.Protocol == checker.CoreAddDeclarationID || key.Protocol == checker.CoreSubDeclarationID || key.Protocol == checker.CoreMulDeclarationID || key.Protocol == checker.CoreDivDeclarationID || key.Protocol == checker.CoreRemDeclarationID {
		if len(constructors) != 2 || constructors[0] != constructors[1] {
			return "", false
		}
	} else if len(constructors) != 1 {
		return "", false
	}
	switch key.Protocol {
	case checker.CoreAddDeclarationID, checker.CoreSubDeclarationID, checker.CoreMulDeclarationID, checker.CoreDivDeclarationID, checker.CoreRemDeclarationID, checker.CoreNegDeclarationID:
		if key.Constructors()[0].Name != "int" && key.Constructors()[0].Name != "float" {
			return "", false
		}
	}
	switch key.Protocol {
	case checker.CoreAddDeclarationID:
		return "({ add: (a, b) => a + b })", true
	case checker.CoreSubDeclarationID:
		return "({ sub: (a, b) => a - b })", true
	case checker.CoreMulDeclarationID:
		if key.Constructors()[0].Name == "int" {
			return "({ mul: (a, b) => a * b + 0 })", true
		}
		return "({ mul: (a, b) => a * b })", true
	case checker.CoreDivDeclarationID:
		if key.Constructors()[0].Name == "int" {
			return "({ div: (a, b) => Math.trunc(a / b) + 0 })", true
		}
		return "({ div: (a, b) => a / b })", true
	case checker.CoreRemDeclarationID:
		if key.Constructors()[0].Name == "int" {
			return "({ rem: (a, b) => a % b + 0 })", true
		}
		return "({ rem: (a, b) => a % b })", true
	case checker.CoreNegDeclarationID:
		if key.Constructors()[0].Name == "int" {
			return "({ neg: (a) => 0 - a })", true
		}
		return "({ neg: (a) => -a })", true
	case checker.CoreAppendDeclarationID:
		switch key.Constructors()[0].Name {
		case "string":
			return "({ append: (a, b) => a + b })", true
		case "Array":
			return "({ append: (a, b) => [...a, ...b] })", true
		}
	}
	return "", false
}

// operatorDictionary is the inline dictionary for a primitive operator, at the
// settings of this build. A generic body calls the dictionary where the direct
// path applies the operator, so under -check-int the int bodies route through
// $checkInt and both paths keep the int contract (design.md#numbers-and-conditions).
// The op string is the one the direct binary path passes to $checkInt,
// so a generic call throws the message its specialised copy throws.
func (e *emitter) operatorDictionary(key checker.ImplementationKey) (string, bool) {
	text, ok := operatorPrimitiveDictionary(key)
	if !ok {
		return "", false
	}
	// operatorPrimitiveDictionary returned true, so the key names a constructor.
	// Div and Rem refuse a zero divisor by precondition, and Append works on string
	// and Array: none of them can leave
	// the int contract, and the direct path checks neither.
	if !e.checkInt || key.Constructors()[0].Name != "int" {
		return text, true
	}
	switch key.Protocol {
	case checker.CoreAddDeclarationID:
		e.intChecksUsed = true
		return "({ add: (a, b) => $checkInt(\"+\", a, b) })", true
	case checker.CoreSubDeclarationID:
		e.intChecksUsed = true
		return "({ sub: (a, b) => $checkInt(\"-\", a, b) })", true
	case checker.CoreMulDeclarationID:
		e.intChecksUsed = true
		return "({ mul: (a, b) => $checkInt(\"*\", a, b) })", true
	}
	return text, true
}

// Export names encode both parts of a dictionary identity so the owning module
// and every importer derive the same collision-free ES export name.
func dictionaryExportName(module string, key checker.ImplementationKey) string {
	return "__quill_dictionary_" + hex.EncodeToString([]byte(dictionaryIdentity(module, key)))
}

func (e *emitter) dictionaryReference(module string, key checker.ImplementationKey) string {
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
		sort.Slice(imports, func(i, j int) bool { return imports[i].key.String() < imports[j].key.String() })
		parts := make([]string, len(imports))
		for i, imported := range imports {
			parts[i] = dictionaryExportName(module, imported.key) + " as " + imported.local
		}
		e.f("import { %s } from %s;\n", strings.Join(parts, ", "), strconv.Quote(e.moduleSpecifier(module)))
	}
}

func (e *emitter) moduleSpecifier(module string) string {
	importer, target := e.modulePath, module
	if path, found := e.moduleOutputs[importer]; found {
		importer = path
	}
	if path, found := e.moduleOutputs[target]; found {
		target = path
	}
	relative, err := modulepath.Specifier(importer, target)
	if err != nil {
		refuse("module import: %s", err)
	}
	return relative
}
