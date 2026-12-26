// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package codegen

import (
	"fmt"
	"go/ast"
	"go/types"
	"math"
	"path/filepath"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/tools/go/packages"

	"github.com/cafecito-games/bt/pkg/bt"
)

const markerPackagePath = "github.com/cafecito-games/bt/pkg/bt"

// budgetTypeName is the quota charging handle a generated member may receive.
const budgetTypeName = "Budget"

// blackboardWriterTypeName is the handle that reads and updates the host
// blackboard, marking a blackboard method as mutating and pinning the group's
// blackboard type.
const blackboardWriterTypeName = "BlackboardWriter"

// handleTypeName wraps a record parameter Lua must pass back as a host-made
// value instead of authoring as a table literal.
const handleTypeName = "Handle"

// optionalTypeName wraps a trailing parameter a leaf may leave out.
const optionalTypeName = "Optional"

// intentsTypeName is the staging handle a generated action method receives.
// Mutating the host environment directly would escape the engine's commit
// semantics, so an action stages through this instead.
const intentsTypeName = "Intents"

var markerKinds = map[string]Kind{
	"FieldGroup":            KindField,
	"QueryGroup":            KindQuery,
	"ActionGroup":           KindAction,
	"BlackboardFieldGroup":  KindBlackboardField,
	"BlackboardMethodGroup": KindBlackboardMethod,
}

// fieldLikeKinds are read without a host call, so they can take no generated
// handle and no parameters.
var fieldLikeKinds = map[Kind]bool{
	KindField:           true,
	KindBlackboardField: true,
}

// scalarAPITypes maps Go basic types onto the bt API type vocabulary.
// Every Go integer kind here converts to int64 without loss, which is what a
// Lua integer is. uint, uint64, and uintptr are deliberately absent: their
// upper range cannot round-trip, and silently truncating a host value is worse
// than refusing to generate for it.
// scalarIntegerRanges bounds every accepted integer kind to its own range.
// uint, uint64 and uintptr are deliberately absent, as elsewhere: their upper
// half does not fit the int64 Lua integers arrive as.
var scalarIntegerRanges = map[types.BasicKind][2]int64{
	types.Int:    {math.MinInt64, math.MaxInt64},
	types.Int8:   {math.MinInt8, math.MaxInt8},
	types.Int16:  {math.MinInt16, math.MaxInt16},
	types.Int32:  {math.MinInt32, math.MaxInt32},
	types.Int64:  {math.MinInt64, math.MaxInt64},
	types.Uint8:  {0, math.MaxUint8},
	types.Uint16: {0, math.MaxUint16},
	types.Uint32: {0, math.MaxUint32},
}

var scalarAPITypes = map[types.BasicKind]string{
	types.Bool:    "bool",
	types.Int:     "int64",
	types.Int8:    "int32",
	types.Int16:   "int32",
	types.Int32:   "int32",
	types.Int64:   "int64",
	types.Uint8:   "int32",
	types.Uint16:  "int32",
	types.Uint32:  "int64",
	types.Float32: "float32",
	types.Float64: "float64",
	types.String:  "string",
}

// Analyze derives the Lua host surface from the Go package at patternDir.
//
// ignorePath names this generator's own output, whose type errors are expected
// while regenerating and are ignored. Errors anywhere else fail the run.
//
// It otherwise fails closed: an exported method on a marked group whose
// signature cannot be projected is an error, never a silent omission, because
// a dropped member is a surface that silently disagrees with its generated
// documentation.
func Analyze(patternDir string, ignorePath string, requireDocs bool) (*Surface, error) {
	mode := packages.NeedName | packages.NeedSyntax | packages.NeedTypes |
		packages.NeedTypesInfo | packages.NeedDeps | packages.NeedImports
	loaded, err := packages.Load(&packages.Config{Mode: mode, Dir: patternDir}, ".")
	if err != nil {
		return nil, fmt.Errorf("bt codegen: loading package: %w", err)
	}
	if len(loaded) != 1 {
		return nil, fmt.Errorf("bt codegen: expected exactly one package in %s, found %d", patternDir, len(loaded))
	}
	pkg := loaded[0]

	analyzer := &analyzer{
		pkg:         pkg,
		requireDocs: requireDocs,
		surface:     &Surface{PackageName: pkg.Name},
		docs:        collectDocComments(pkg),
		recordSeen:  map[string]bool{},
		enumSeen:    map[string]bool{},

		recordClasses: map[string]string{},
		classOwners:   map[string]string{},

		methodEnvTypes:        map[string]types.Type{},
		methodBlackboardTypes: map[string]types.Type{},
		imports:               map[string]struct{}{},
	}
	if err := analyzer.run(); err != nil {
		return nil, err
	}
	if err := analyzer.checkClassDirectives(); err != nil {
		return nil, err
	}
	if err := analyzer.checkChannelDirectives(); err != nil {
		return nil, err
	}
	// Checked after analysis: whether an error matters depends on what this run
	// is about to declare.
	if err := firstForeignError(pkg, ignorePath, analyzer.surface); err != nil {
		return nil, err
	}
	for path := range analyzer.imports {
		analyzer.surface.Imports = append(analyzer.surface.Imports, path)
	}
	sort.Strings(analyzer.surface.Imports)
	return analyzer.surface, nil
}

// firstForeignError reports the first package error that did not originate in
// the generator's own output file.
// firstForeignError reports the first type error that is genuinely the host's.
//
// Two kinds are expected while regenerating and are ignored. Errors inside the
// generator's own output are stale by definition, since it is about to be
// rewritten. Errors elsewhere that report a symbol this run will define are the
// bootstrap case: a host wires up RegisterQueries before the file declaring it
// exists, and refusing that would make the first generation impossible.
func firstForeignError(pkg *packages.Package, ignorePath string, surface *Surface) error {
	pending := pendingSymbols(surface)
	groupsByRegistrar := make(map[string]Group, len(surface.Groups))
	for _, group := range surface.Groups {
		groupsByRegistrar["Register"+group.GoName] = group
	}
	resolvedIgnore := ""
	if ignorePath != "" {
		if absolute, err := filepath.Abs(ignorePath); err == nil {
			resolvedIgnore = absolute
		}
	}
	for _, packageError := range pkg.Errors {
		if resolvedIgnore != "" {
			file, _, _ := strings.Cut(packageError.Pos, ":")
			if absolute, err := filepath.Abs(file); err == nil && absolute == resolvedIgnore {
				continue
			}
		}
		if name, isUndefined := undefinedSymbol(packageError.Msg); isUndefined && pending[name] {
			continue
		}
		if resolvedIgnore != "" && staleResolverTransition(packageError.Msg, groupsByRegistrar) {
			continue
		}
		return fmt.Errorf("bt codegen: package %s has errors: %v", pkg.Name, packageError)
	}
	return nil
}

// staleResolverTransition reports whether a type error at a generated
// Register<Group> call is solely due to the group switching between pointer and
// value receivers while regenerating ignorePath. Any other call or argument
// mismatch remains a foreign error.
func staleResolverTransition(message string, groupsByRegistrar map[string]Group) bool {
	if rest, found := strings.CutPrefix(message, "in call to "); found {
		name, detail, hasComma := strings.Cut(rest, ", ")
		group, known := groupsByRegistrar[name]
		if !hasComma || !known {
			return false
		}
		actual, expected, hasSplit := strings.Cut(detail, " does not match inferred type ")
		if !hasSplit {
			return false
		}
		actualSig, _, hasOf := strings.Cut(strings.TrimPrefix(actual, "type "), " of ")
		expectedSig, _, hasFor := strings.Cut(expected, " for ")
		if !hasOf || !hasFor || !strings.HasPrefix(actual, "type ") {
			return false
		}
		return matchingResolverTransition(actualSig, expectedSig, group)
	}
	if prefix, name, found := strings.Cut(message, " value in argument to "); found {
		group, known := groupsByRegistrar[name]
		if !known {
			return false
		}
		actual, expectedSig, hasSplit := strings.Cut(prefix, ") as ")
		if !hasSplit {
			return false
		}
		_, actualSig, hasValueType := strings.Cut(actual, "(value of type ")
		if !hasValueType {
			return false
		}
		return matchingResolverTransition(actualSig, expectedSig, group)
	}
	return false
}

// matchingResolverTransition reports whether actualSig and expectedSig accept
// the exact same *LuaSession parameter type and differ only by the group's
// pointer-vs-value return transition.
func matchingResolverTransition(actualSig, expectedSig string, group Group) bool {
	newReturn, oldReturn := resolverReturnTransition(group)
	actualParam, actualOK := resolverSessionParamType(actualSig, newReturn)
	expectedParam, expectedOK := resolverSessionParamType(expectedSig, oldReturn)
	return actualOK && expectedOK && actualParam == expectedParam
}

// resolverSessionParamType extracts the normalized *LuaSession[...] parameter
// type from a signature of the form "func([name ]*<pkg>.LuaSession[B, E]) <ret>".
func resolverSessionParamType(signature, expectedReturn string) (string, bool) {
	body, hasFunc := strings.CutPrefix(signature, "func(")
	if !hasFunc {
		return "", false
	}
	param, hasReturn := strings.CutSuffix(body, ") "+expectedReturn)
	if !hasReturn || param == "" {
		return "", false
	}
	if !strings.HasPrefix(param, "*") {
		name, typePart, hasSpace := strings.Cut(param, " ")
		if !hasSpace || name == "" || strings.ContainsAny(name, "*[](),") {
			return "", false
		}
		param = typePart
	}
	if !strings.HasPrefix(param, "*") || !strings.HasSuffix(param, "]") {
		return "", false
	}
	openIndex := strings.Index(param, ".LuaSession[")
	if openIndex < 0 {
		return "", false
	}
	bracketStart := openIndex + len(".LuaSession")
	depth := 0
	for index := bracketStart; index < len(param); index++ {
		switch param[index] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 && index != len(param)-1 {
				return "", false
			}
			if depth < 0 {
				return "", false
			}
		}
	}
	if depth != 0 {
		return "", false
	}
	return param, true
}

func resolverReturnTransition(group Group) (newReturn, oldReturn string) {
	if group.ValueReceiver {
		return group.GoName, "*" + group.GoName
	}
	return "*" + group.GoName, group.GoName
}

// undefinedSymbol reads the name out of the compiler's undefined-identifier
// message, which is the only error shape the bootstrap case produces.
func undefinedSymbol(message string) (string, bool) {
	name, found := strings.CutPrefix(message, "undefined: ")
	if !found {
		return "", false
	}
	// A qualified or dotted name is someone else's problem, not a symbol of
	// ours: every name this generator declares is a bare package-scope one.
	if strings.ContainsAny(name, ". ") {
		return "", false
	}
	return name, true
}

// pendingSymbols names every package-scope symbol Emit will declare for a
// surface, so a reference to one that does not exist yet is not an error.
func pendingSymbols(surface *Surface) map[string]bool {
	pending := map[string]bool{
		"RegisterSurfaceEnums": true,
		"luaOptional":          true,
		"luaOptionalHandle":    true,
		"luaHandlePool":        true,
		"luaList":              true,
	}
	for _, group := range surface.Groups {
		pending["Register"+group.GoName] = true
	}
	for _, record := range surface.Records {
		pending[lowerFirstRune(record.GoName)+"Fields"] = true
	}
	return pending
}

// lowerFirstRune mirrors the emitter's helper-naming convention.
func lowerFirstRune(name string) string {
	if name == "" {
		return name
	}
	return strings.ToLower(name[:1]) + name[1:]
}

type analyzer struct {
	pkg         *packages.Package
	requireDocs bool
	surface     *Surface
	docs        map[string]string
	recordSeen  map[string]bool
	enumSeen    map[string]bool
	// recordClasses maps each projected record's Go type name to the Lua class
	// name it renders as, so a type reached again resolves to the same class.
	recordClasses map[string]string
	// classOwners maps each claimed Lua class name back to the Go type that
	// claimed it, so two types cannot quietly merge into one class.
	classOwners map[string]string
	// methodEnvTypes records the environment each staging method pins, keyed by
	// "<Group>.<Method>", so a group can reject methods that disagree.
	methodEnvTypes map[string]types.Type
	// methodBlackboardTypes records the blackboard each writing method pins.
	methodBlackboardTypes map[string]types.Type
	// imports collects package paths the generated file needs.
	imports map[string]struct{}
}

func (a *analyzer) run() error {
	scope := a.pkg.Types.Scope()
	var groupNames []string
	groups := map[string]Kind{}

	for _, name := range scope.Names() {
		object, isType := scope.Lookup(name).(*types.TypeName)
		if !isType {
			continue
		}
		named, isNamed := object.Type().(*types.Named)
		if !isNamed {
			continue
		}
		structType, isStruct := named.Underlying().(*types.Struct)
		if !isStruct {
			continue
		}
		kind, found, err := a.groupKind(name, structType)
		if err != nil {
			return err
		}
		if found {
			groups[name] = kind
			groupNames = append(groupNames, name)
		}
	}
	sort.Strings(groupNames)

	for _, name := range groupNames {
		group, err := a.analyzeGroup(name, groups[name])
		if err != nil {
			return err
		}
		a.surface.Groups = append(a.surface.Groups, *group)
	}
	return nil
}

// groupKind reports which marker a struct embeds, if any. A group embedding
// anything else is refused: Go promotes the embedded type's methods, which
// would widen the Lua surface without anyone declaring a method.
func (a *analyzer) groupKind(typeName string, structType *types.Struct) (Kind, bool, error) {
	var kind Kind
	found := false
	for field := range structType.Fields() {
		if !field.Embedded() {
			continue
		}
		markerKind, isMarker := a.markerKind(field.Type())
		if !isMarker {
			continue
		}
		if found {
			return "", false, fmt.Errorf("bt codegen: %s embeds more than one surface group marker", typeName)
		}
		kind, found = markerKind, true
	}
	if !found {
		return "", false, nil
	}

	// The type is a group, so every other embed is now fatal.
	for field := range structType.Fields() {
		if !field.Embedded() {
			continue
		}
		if _, isMarker := a.markerKind(field.Type()); !isMarker {
			return "", false, a.embeddingError(typeName, field.Type().String())
		}
	}
	return kind, true, nil
}

// markerKind reports the surface role of an embedded bt marker type.
func (a *analyzer) markerKind(embedded types.Type) (Kind, bool) {
	named, isNamed := embedded.(*types.Named)
	if !isNamed {
		return "", false
	}
	object := named.Obj()
	if object.Pkg() == nil || object.Pkg().Path() != markerPackagePath {
		return "", false
	}
	kind, isMarker := markerKinds[object.Name()]
	return kind, isMarker
}

func (a *analyzer) embeddingError(typeName, embedded string) error {
	return fmt.Errorf(
		"bt codegen: surface group %s embeds %s; Go promotes its methods onto the Lua surface, "+
			"so a group may embed only its bt marker",
		typeName, embedded,
	)
}

// intentsEnvType reports the host environment type argument of a bt.Intents
// parameter, or false when parameter is something else.
func (a *analyzer) intentsEnvType(parameter types.Type) (types.Type, bool) {
	return a.handleTypeArgument(parameter, intentsTypeName)
}

// handleTypeArgument reports the single type argument of a generic bt handle
// named handleName, or false when parameter is something else.
func (a *analyzer) handleTypeArgument(parameter types.Type, handleName string) (types.Type, bool) {
	named, isNamed := parameter.(*types.Named)
	if !isNamed {
		return nil, false
	}
	object := named.Obj()
	if object.Pkg() == nil || object.Pkg().Path() != markerPackagePath || object.Name() != handleName {
		return nil, false
	}
	arguments := named.TypeArgs()
	if arguments == nil || arguments.Len() != 1 {
		return nil, false
	}
	return arguments.At(0), true
}

// injectionFor reports the handle the generator supplies for a parameter, and
// its type argument when that handle is bt.Intents or bt.BlackboardWriter.
func (a *analyzer) injectionFor(parameter types.Type) (Injection, types.Type) {
	if envType, isIntents := a.intentsEnvType(parameter); isIntents {
		return InjectIntents, envType
	}
	if blackboardType, isWriter := a.handleTypeArgument(parameter, blackboardWriterTypeName); isWriter {
		return InjectBlackboard, blackboardType
	}
	named, isNamed := parameter.(*types.Named)
	if !isNamed {
		return InjectNone, nil
	}
	object := named.Obj()
	if object.Pkg() == nil {
		return InjectNone, nil
	}
	switch {
	case object.Pkg().Path() == markerPackagePath && object.Name() == budgetTypeName:
		return InjectBudget, nil
	case object.Pkg().Path() == "context" && object.Name() == "Context":
		return InjectContext, nil
	}
	return InjectNone, nil
}

// goTypeSource renders a type as Go source for the generated file, recording
// any package it needs to import. The generated file lives in the analyzed
// package, so types declared there need no qualifier.
func (a *analyzer) goTypeSource(target types.Type) string {
	return types.TypeString(target, func(pkg *types.Package) string {
		if pkg == a.pkg.Types {
			return ""
		}
		a.imports[pkg.Path()] = struct{}{}
		return pkg.Name()
	})
}

func (a *analyzer) analyzeGroup(typeName string, kind Kind) (*Group, error) {
	object := a.pkg.Types.Scope().Lookup(typeName)
	named, _ := object.Type().(*types.Named)
	group := &Group{GoName: typeName, Kind: kind}

	pointer := types.NewPointer(named)
	methodSet := types.NewMethodSet(pointer)
	type entry struct {
		name   string
		method *types.Func
	}
	var entries []entry
	for selection := range methodSet.Methods() {
		method, isFunc := selection.Obj().(*types.Func)
		if !isFunc || !method.Exported() {
			continue
		}
		if method.Pkg() != a.pkg.Types {
			continue
		}
		entries = append(entries, entry{name: method.Name(), method: method})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	valueReceiver := len(entries) > 0
	for _, item := range entries {
		if signature, isSignature := item.method.Type().(*types.Signature); isSignature && signature.Recv() != nil {
			if _, isPointer := signature.Recv().Type().(*types.Pointer); isPointer {
				valueReceiver = false
				break
			}
		}
	}
	group.ValueReceiver = valueReceiver

	luaNames := map[string]string{}
	var envType, blackboardType types.Type
	for _, item := range entries {
		member, err := a.analyzeMethod(typeName, kind, item.method)
		if err != nil {
			return nil, err
		}
		if member.Stages {
			staged := a.methodEnvTypes[typeName+"."+member.GoName]
			if envType != nil && !types.Identical(envType, staged) {
				return nil, fmt.Errorf(
					"bt codegen: %s stages against both %s and %s; one group serves one host environment",
					typeName, a.goTypeSource(envType), a.goTypeSource(staged),
				)
			}
			envType = staged
		}
		if member.Mutates {
			written := a.methodBlackboardTypes[typeName+"."+member.GoName]
			if blackboardType != nil && !types.Identical(blackboardType, written) {
				return nil, fmt.Errorf(
					"bt codegen: %s writes both %s and %s; one group serves one host blackboard",
					typeName, a.goTypeSource(blackboardType), a.goTypeSource(written),
				)
			}
			blackboardType = written
		}
		if existing, clash := luaNames[member.LuaName]; clash {
			return nil, fmt.Errorf(
				"bt codegen: %s.%s and %s.%s both map to Lua name %q",
				typeName, existing, typeName, member.GoName, member.LuaName,
			)
		}
		luaNames[member.LuaName] = member.GoName
		group.Members = append(group.Members, *member)
	}
	if envType != nil {
		group.EnvGoName = a.goTypeSource(envType)
		if err := a.refuseDirectField(typeName, named, envType, "host environment",
			"mutate it without staging, and that change would survive both a failure return and a fault",
			"bt.Intents"); err != nil {
			return nil, err
		}
	}
	if blackboardType != nil {
		group.BlackboardGoName = a.goTypeSource(blackboardType)
		if err := a.refuseDirectField(typeName, named, types.NewPointer(blackboardType), "host blackboard",
			"mutate it without marking it dirty, and the engine would drop the change",
			"bt.BlackboardWriter"); err != nil {
			return nil, err
		}
	}
	return group, nil
}

// refuseDirectField rejects a group that holds host state the generated handle
// exists to mediate. Keeping it in a field leaves a route around the handle,
// and Go cannot intercept the mutation that takes it.
func (a *analyzer) refuseDirectField(
	typeName string,
	named *types.Named,
	held types.Type,
	label string,
	consequence string,
	handle string,
) error {
	structType, isStruct := named.Underlying().(*types.Struct)
	if !isStruct {
		return nil
	}
	for field := range structType.Fields() {
		if !types.Identical(field.Type(), held) {
			continue
		}
		return fmt.Errorf(
			"bt codegen: group %s holds the %s in field %q; a method could then %s. Drop the field and "+
				"go through the %s parameter instead",
			typeName, label, field.Name(), consequence, handle,
		)
	}
	return nil
}

func (a *analyzer) analyzeMethod(typeName string, kind Kind, method *types.Func) (*Member, error) {
	signature, _ := method.Type().(*types.Signature)
	// Lua has no way to name a type argument, so no single binding could call it.
	if signature.TypeParams().Len() > 0 {
		return nil, fmt.Errorf(
			"bt codegen: %s.%s declares type parameters; a Lua leaf cannot supply type arguments, "+
				"so give the method concrete types or leave it unexported",
			typeName, method.Name(),
		)
	}
	docKey := typeName + "." + method.Name()
	parameterNames := make([]string, 0, signature.Params().Len())
	for parameter := range signature.Params().Variables() {
		parameterNames = append(parameterNames, parameter.Name())
	}
	// A directive is not documentation, so it is read out of the raw comment
	// and stripped before the rest is split into the member's description and
	// its per-parameter hover text. Splitting first would lose a directive
	// written directly under a parameter line, which runs until a blank line:
	// the directive would be read as that parameter's documentation, leaking
	// into the designer's hover text and declaring nothing.
	doc := a.docs[docKey]
	description, parameterDescriptions := splitParameterDocs(stripDirectives(doc), parameterNames)

	member := &Member{
		GoName:      method.Name(),
		LuaName:     snakeCase(method.Name()),
		Description: description,
	}
	if override, hasOverride := parseNameDirective(doc); hasOverride {
		member.LuaName = override
	}
	channel, err := a.methodChannel(docKey, kind, doc)
	if err != nil {
		return nil, err
	}
	member.Channel = channel
	if a.requireDocs && member.Description == "" {
		return nil, fmt.Errorf(
			"bt codegen: %s has no doc comment; the comment becomes its hover documentation "+
				"(pass --require-docs=false to allow undocumented members)",
			docKey,
		)
	}

	seen := map[Injection]bool{}
	sawLuaParam := false
	sawOptionalParam := false
	for index := range signature.Params().Len() {
		parameter := signature.Params().At(index)
		if signature.Variadic() && index == signature.Params().Len()-1 {
			return nil, fmt.Errorf("bt codegen: %s is variadic, which the Lua bridge cannot express", docKey)
		}
		if injection, envType := a.injectionFor(parameter.Type()); injection != InjectNone {
			if sawLuaParam {
				return nil, fmt.Errorf(
					"bt codegen: %s takes the generated %s handle after a parameter Lua supplies; every "+
						"generated handle must come first, so the Lua signature is the parameters that follow",
					docKey, injection,
				)
			}
			if injection == InjectIntents {
				if kind != KindAction {
					return nil, fmt.Errorf(
						"bt codegen: %s group method %s takes bt.Intents, but only an action group may "+
							"stage host mutations; move it to an ActionGroup",
						kind, docKey,
					)
				}
				member.Stages = true
				a.methodEnvTypes[typeName+"."+method.Name()] = envType
			}
			if injection == InjectBudget && fieldLikeKinds[kind] {
				return nil, fmt.Errorf(
					"bt codegen: %s %s takes bt.Budget, but it is resolved without a host call and "+
						"cannot charge; move it to a group whose members are called",
					kind, docKey,
				)
			}
			if injection == InjectContext && fieldLikeKinds[kind] {
				return nil, fmt.Errorf(
					"bt codegen: %s %s takes a context.Context, but it is resolved without a host call "+
						"and has none; move it to a group whose members are called",
					kind, docKey,
				)
			}
			if injection == InjectBlackboard {
				if kind != KindBlackboardMethod && kind != KindAction {
					return nil, fmt.Errorf(
						"bt codegen: %s %s takes bt.BlackboardWriter, but only a blackboard method or action may "+
							"write the host blackboard; move it to a BlackboardMethodGroup or ActionGroup",
						kind, docKey,
					)
				}
				member.Mutates = true
				a.methodBlackboardTypes[typeName+"."+method.Name()] = envType
			}
			if seen[injection] {
				return nil, fmt.Errorf("bt codegen: %s takes the %s handle twice", docKey, injection)
			}
			seen[injection] = true
			member.Params = append(member.Params, Param{GoName: parameter.Name(), Inject: injection})
			continue
		}
		sawLuaParam = true
		resolved, err := a.resolveType(parameter.Type(), docKey+" parameter "+parameter.Name())
		if err != nil {
			return nil, err
		}
		// A Lua call omits arguments only from the end, so a required parameter
		// after an optional one could never be reached.
		if sawOptionalParam && !resolved.Optional {
			return nil, fmt.Errorf(
				"bt codegen: %s takes required parameter %s after a bt.Optional one; Lua omits "+
					"arguments only from the end, so every optional parameter must come last",
				docKey, parameter.Name())
		}
		if resolved.Optional {
			sawOptionalParam = true
		}
		name := parameter.Name()
		if name == "" {
			name = fmt.Sprintf("arg%d", index+1)
		}
		member.Params = append(member.Params, Param{
			GoName:      name,
			LuaName:     snakeCase(name),
			Description: parameterDescriptions[parameter.Name()],
			Type:        resolved,
		})
	}

	if fieldLikeKinds[kind] {
		for _, parameter := range member.Params {
			if parameter.Inject == InjectNone {
				return nil, fmt.Errorf(
					"bt codegen: %s %s takes parameters, but it is read without a call; move it to a "+
						"group whose members are called",
					kind, docKey,
				)
			}
		}
	}

	if kind == KindAction && !member.Stages {
		return nil, fmt.Errorf(
			"bt codegen: action %s does not take a bt.Intents parameter, so it cannot stage a host "+
				"mutation. An action that mutates directly survives a failure return and a fault, "+
				"breaking rollback; an action that mutates nothing belongs on a QueryGroup",
			docKey,
		)
	}

	results := signature.Results()
	if results.Len() == 2 {
		if !isErrorType(results.At(1).Type()) {
			return nil, fmt.Errorf(
				"bt codegen: %s returns two values and the second is %s; only a trailing error may "+
					"accompany the value a Lua surface member returns",
				docKey, results.At(1).Type().String(),
			)
		}
		if fieldLikeKinds[kind] {
			return nil, fmt.Errorf(
				"bt codegen: %s %s returns an error, but it is read without a call and has no way to "+
					"report one; move it to a group whose members are called",
				kind, docKey,
			)
		}
		member.ReturnsError = true
	}
	if results.Len() == 0 || results.Len() > 2 {
		return nil, fmt.Errorf(
			"bt codegen: %s returns %d values; a Lua surface member returns one value, optionally "+
				"followed by an error",
			docKey, results.Len(),
		)
	}
	resolved, err := a.resolveType(results.At(0).Type(), docKey+" result")
	if err != nil {
		return nil, err
	}
	member.Return = Value{Type: resolved}
	return member, nil
}

// resolveType maps a Go type onto the bt API vocabulary, registering any
// struct record or string enum it reaches.
func (a *analyzer) resolveType(goType types.Type, context string) (Type, error) {
	if wrapped, isHandle := a.handleTypeArgument(goType, handleTypeName); isHandle {
		inner, err := a.resolveType(wrapped, context)
		if err != nil {
			return Type{}, err
		}
		if inner.Record == "" {
			return Type{}, fmt.Errorf(
				"bt codegen: %s wraps %s in bt.Handle, which only wraps a struct the surface projects",
				context, inner.GoName)
		}
		// A handle always arrives as a value or nil, so it is nullable whether
		// or not the wrapped type was written as a pointer.
		inner.Nullable = true
		inner.Handle = true
		inner.GoName = "bt.Handle[" + inner.Record + "]"
		return inner, nil
	}
	if wrapped, isOptional := a.handleTypeArgument(goType, optionalTypeName); isOptional {
		inner, err := a.resolveType(wrapped, context)
		if err != nil {
			return Type{}, err
		}
		if inner.Record != "" {
			return Type{}, fmt.Errorf(
				"bt codegen: %s wraps record %s in bt.Optional, which wraps only a scalar; a record "+
					"parameter is already absent when the table omits it", context, inner.Record)
		}
		inner.Optional = true
		inner.GoName = "bt.Optional[" + inner.GoName + "]"
		return inner, nil
	}
	if pointer, isPointer := goType.(*types.Pointer); isPointer {
		inner, err := a.resolveType(pointer.Elem(), context)
		if err != nil {
			return Type{}, err
		}
		element := inner
		inner.Nullable = true
		inner.GoName = "*" + inner.GoName
		inner.Element = &element
		return inner, nil
	}
	if slice, isSlice := goType.(*types.Slice); isSlice {
		element, err := a.resolveType(slice.Elem(), context)
		if err != nil {
			return Type{}, err
		}
		return Type{
			API:         "list<" + element.API + ">",
			GoName:      "[]" + element.GoName,
			Record:      element.Record,
			RecordClass: element.RecordClass,
			Element:     &element,
		}, nil
	}

	named, isNamed := goType.(*types.Named)
	if !isNamed {
		basic, isBasic := goType.(*types.Basic)
		if !isBasic {
			return Type{}, a.unsupportedType(goType, context)
		}
		api, isScalar := scalarAPITypes[basic.Kind()]
		if !isScalar {
			return Type{}, a.unsupportedType(goType, context)
		}
		return withIntegerRange(Type{API: api, GoName: basic.Name()}, basic.Kind()), nil
	}

	switch underlying := named.Underlying().(type) {
	case *types.Basic:
		if underlying.Kind() == types.String {
			enum, err := a.registerEnum(named)
			if err != nil {
				return Type{}, err
			}
			if enum != "" {
				return Type{API: enum, GoName: named.Obj().Name(), Enum: true}, nil
			}
			return Type{API: "string", GoName: named.Obj().Name()}, nil
		}
		api, isScalar := scalarAPITypes[underlying.Kind()]
		if !isScalar {
			return Type{}, a.unsupportedType(goType, context)
		}
		return withIntegerRange(Type{API: api, GoName: named.Obj().Name()}, underlying.Kind()), nil
	case *types.Struct:
		if err := a.registerRecord(named, underlying); err != nil {
			return Type{}, err
		}
		name := named.Obj().Name()
		return Type{API: "table", GoName: name, Record: name, RecordClass: a.recordClasses[name]}, nil
	default:
		return Type{}, a.unsupportedType(goType, context)
	}
}

// withIntegerRange stamps an integer type with its own range, so a generated
// decode can refuse a value Lua supplies outside it rather than truncate.
func withIntegerRange(resolved Type, kind types.BasicKind) Type {
	if bounds, isInteger := scalarIntegerRanges[kind]; isInteger {
		resolved.Minimum, resolved.Maximum = bounds[0], bounds[1]
	}
	return resolved
}

// isErrorType reports whether target is the builtin error interface.
func isErrorType(target types.Type) bool {
	named, isNamed := target.(*types.Named)
	if !isNamed {
		return false
	}
	return named.Obj().Pkg() == nil && named.Obj().Name() == "error"
}

func (a *analyzer) unsupportedType(goType types.Type, context string) error {
	return fmt.Errorf(
		"bt codegen: %s has unsupported type %s; the Lua surface accepts bool, int32, int64, "+
			"float32, float64, string, named string enums, structs, slices, and pointers to those",
		context, goType.String(),
	)
}

func (a *analyzer) registerRecord(named *types.Named, structType *types.Struct) error {
	name := named.Obj().Name()
	if a.recordSeen[name] {
		return nil
	}
	a.recordSeen[name] = true

	doc := a.docs[name]
	class, err := a.claimRecordClass(name, doc)
	if err != nil {
		return err
	}
	record := Record{GoName: name, Class: class, Description: flattenDoc(stripDirectives(doc))}
	for field := range structType.Fields() {
		if !field.Exported() {
			continue
		}
		resolved, err := a.resolveType(field.Type(), name+"."+field.Name())
		if err != nil {
			return err
		}
		description := flattenDoc(a.docs[name+"."+field.Name()])
		if a.requireDocs && description == "" {
			return fmt.Errorf(
				"bt codegen: %s.%s has no doc comment; the comment becomes its hover documentation",
				name, field.Name(),
			)
		}
		record.Fields = append(record.Fields, RecordField{
			GoName:      field.Name(),
			LuaName:     snakeCase(field.Name()),
			Description: description,
			Type:        resolved,
		})
	}
	a.surface.Records = append(a.surface.Records, record)
	return nil
}

// methodChannel resolves the side-effect channel a member declares with
// //bt:channel, refusing the directive where it cannot mean anything.
//
// A channel says "this call stages onto that channel", which only an action
// does, so the directive on anything else is a mistake about what the member
// is rather than a harmless annotation.
func (a *analyzer) methodChannel(docKey string, kind Kind, doc string) (string, error) {
	channel, declared := parseChannelDirective(doc)
	if !declared {
		return "", nil
	}
	if kind != KindAction {
		return "", fmt.Errorf(
			"bt codegen: %s %s declares //bt:channel %s, but only an action stages onto a channel; "+
				"drop the directive or move the method to an ActionGroup",
			kind, docKey, channel,
		)
	}
	if !luaChannelPattern.MatchString(channel) {
		return "", fmt.Errorf(
			"bt codegen: %s declares //bt:channel %q, which must match %s; a channel name is read by "+
				"editor tooling and spelled like the rest of the Lua surface",
			docKey, channel, luaChannelPattern,
		)
	}
	if channel == bt.LuaEventsChannel {
		return "", fmt.Errorf(
			"bt codegen: %s declares //bt:channel %s, which the engine owns for ctx.emit; a host "+
				"action staged onto it would be published with the event channel's commit semantics, "+
				"which the engine does not apply to it. Name the channel after what the action does",
			docKey, channel,
		)
	}
	return channel, nil
}

// checkChannelDirectives refuses a //bt:channel on a type declaration, the one
// place the per-member check cannot see it. Only a method stages, so the
// directive on a record or an enum names nothing.
func (a *analyzer) checkChannelDirectives() error {
	scope := a.pkg.Types.Scope()
	for _, name := range scope.Names() {
		if _, isType := scope.Lookup(name).(*types.TypeName); !isType {
			continue
		}
		channel, declared := parseChannelDirective(a.docs[name])
		if !declared {
			continue
		}
		return fmt.Errorf(
			"bt codegen: %s declares //bt:channel %s, but a type does not stage; the directive names "+
				"the channel an action method stages onto",
			name, channel,
		)
	}
	return nil
}

// claimRecordClass resolves the Lua class name a record renders as, honouring a
// //bt:class override, and records which Go type claimed it.
//
// The override exists because a host's Go type name and the class name its
// designers read are not always the same thing: a projection named LuaTarget in
// Go to distinguish it from a domain type reads better as BT.Target in the
// editor.
func (a *analyzer) claimRecordClass(goName string, doc string) (string, error) {
	class := goName
	if override, hasOverride := parseClassDirective(doc); hasOverride {
		if !luaClassPattern.MatchString(override) {
			return "", fmt.Errorf(
				"bt codegen: %s declares //bt:class %q, which must match %s; the renderer accepts "+
					"only a plain identifier as a class name",
				goName, override, luaClassPattern,
			)
		}
		class = override
	}
	if owner, claimed := a.classOwners[class]; claimed {
		return "", fmt.Errorf(
			"bt codegen: %s and %s both render as Lua class %s; two records cannot share a class, "+
				"since merging them would produce a type whose fields depend on traversal order",
			owner, goName, class,
		)
	}
	a.classOwners[class] = goName
	a.recordClasses[goName] = class
	return class, nil
}

// checkClassDirectives refuses the two //bt:class mistakes that only surface
// once the whole package is known: a directive on a declaration the surface
// never projects as a record, and a class that collides with the alias a
// parameter enum renders as.
func (a *analyzer) checkClassDirectives() error {
	scope := a.pkg.Types.Scope()
	for _, name := range scope.Names() {
		if _, isType := scope.Lookup(name).(*types.TypeName); !isType {
			continue
		}
		if a.recordSeen[name] {
			continue
		}
		override, hasOverride := parseClassDirective(a.docs[name])
		if !hasOverride {
			continue
		}
		return fmt.Errorf(
			"bt codegen: %s declares //bt:class %s, but the surface does not project it as a record; "+
				"the directive names the Lua class of a struct reached from a member's parameters or result",
			name, override,
		)
	}

	enumAliases := make(map[string]string, len(a.surface.Enums))
	for _, enum := range a.surface.Enums {
		enumAliases[enumAliasName(enum.LuaName)] = enum.GoName
	}
	for _, record := range a.surface.Records {
		if enumGoName, collides := enumAliases[record.Class]; collides {
			return fmt.Errorf(
				"bt codegen: record %s renders as Lua class %s, which is already the alias for enum %s; "+
					"give one of them a different name",
				record.GoName, record.Class, enumGoName,
			)
		}
	}
	return nil
}

// enumAliasName mirrors how the renderer names a parameter enum's alias, which
// is the one other thing that can occupy a class name in the namespace: each
// run of letters in the enum's Lua name is title-cased, so "target_kind"
// becomes "TargetKind".
func enumAliasName(luaName string) string {
	var builder strings.Builder
	for part := range strings.SplitSeq(strings.ReplaceAll(luaName, ".", "_"), "_") {
		builder.WriteString(titleCaseWord(part))
	}
	return builder.String()
}

// titleCaseWord uppercases the first letter of each run of letters and
// lowercases the rest, as the renderer does, so "last_seen_x" yields
// "LastSeenX".
func titleCaseWord(word string) string {
	runes := []rune(word)
	previousWasLetter := false
	for index, letter := range runes {
		switch {
		case !unicode.IsLetter(letter):
			previousWasLetter = false
		case previousWasLetter:
			runes[index] = unicode.ToLower(letter)
		default:
			runes[index] = unicode.ToUpper(letter)
			previousWasLetter = true
		}
	}
	return string(runes)
}

// registerEnum collects the package-scope constants of a named string type,
// which together form a closed vocabulary the Lua side can be typed against.
func (a *analyzer) registerEnum(named *types.Named) (string, error) {
	name := named.Obj().Name()
	if a.enumSeen[name] {
		return snakeCase(name), nil
	}

	var values []string
	scope := a.pkg.Types.Scope()
	for _, objectName := range scope.Names() {
		constant, isConst := scope.Lookup(objectName).(*types.Const)
		if !isConst {
			continue
		}
		constNamed, isNamed := constant.Type().(*types.Named)
		if !isNamed || constNamed.Obj().Name() != name {
			continue
		}
		values = append(values, strings.Trim(constant.Val().String(), `"`))
	}
	if len(values) == 0 {
		return "", nil
	}
	sort.Strings(values)

	a.enumSeen[name] = true
	a.surface.Enums = append(a.surface.Enums, Enum{
		GoName:      name,
		LuaName:     snakeCase(name),
		Description: flattenDoc(a.docs[name]),
		Values:      values,
	})
	return snakeCase(name), nil
}

// collectDocComments indexes doc comments by "Type", "Type.Member", and
// "Type.Method#param". Doc comments do not survive compilation, so this is the
// only route from a Go comment to editor hover text.
func collectDocComments(pkg *packages.Package) map[string]string {
	docs := map[string]string{}
	for _, file := range pkg.Syntax {
		for _, declaration := range file.Decls {
			switch typed := declaration.(type) {
			case *ast.FuncDecl:
				if typed.Recv == nil || len(typed.Recv.List) == 0 {
					continue
				}
				receiver := receiverTypeName(typed.Recv.List[0].Type)
				if receiver == "" {
					continue
				}
				docs[receiver+"."+typed.Name.Name] = commentText(typed.Doc)
			case *ast.GenDecl:
				for _, spec := range typed.Specs {
					typeSpec, isType := spec.(*ast.TypeSpec)
					if !isType {
						continue
					}
					text := commentText(typeSpec.Doc)
					if text == "" {
						text = commentText(typed.Doc)
					}
					docs[typeSpec.Name.Name] = text
					structType, isStruct := typeSpec.Type.(*ast.StructType)
					if !isStruct {
						continue
					}
					for _, field := range structType.Fields.List {
						for _, fieldName := range field.Names {
							fieldDoc := commentText(field.Doc)
							if fieldDoc == "" {
								fieldDoc = commentText(field.Comment)
							}
							docs[typeSpec.Name.Name+"."+fieldName.Name] = fieldDoc
						}
					}
				}
			}
		}
	}
	return docs
}

func receiverTypeName(expr ast.Expr) string {
	switch typed := expr.(type) {
	case *ast.StarExpr:
		return receiverTypeName(typed.X)
	case *ast.Ident:
		return typed.Name
	default:
		return ""
	}
}

func commentText(group *ast.CommentGroup) string {
	if group == nil {
		return ""
	}
	var lines []string
	for _, comment := range group.List {
		text := strings.TrimPrefix(comment.Text, "//")
		text = strings.TrimPrefix(text, "/*")
		text = strings.TrimSuffix(text, "*/")
		lines = append(lines, strings.TrimSpace(text))
	}
	// Lines are kept separate because a method's doc comment can carry
	// per-parameter documentation, which is line-structured. Descriptions are
	// flattened where they are used.
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// flattenDoc collapses a doc comment to the single line a description is.
func flattenDoc(doc string) string {
	return strings.Join(strings.Fields(doc), " ")
}
