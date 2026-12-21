// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
)

const (
	childrenFieldName = "Children"
	childFieldName    = "Child"
)

type paramField struct {
	key       string
	fieldName string
	index     int
	kind      ParamKind
	enumRef   string
}

func (field paramField) kindLabel() string {
	if field.enumRef != "" {
		return "enum(" + field.enumRef + ")"
	}
	return string(field.kind)
}

type nodeRegistration struct {
	name          string
	goType        reflect.Type
	shape         NodeShape
	childrenIndex int
	childIndex    int
	params        map[string]paramField
	paramKeys     []string
}

type bindingResolver[P any] struct {
	kind     ParamKind
	resolve  func(params P) reflect.Value
	int32Fn  func(params P) int32
	int64Fn  func(params P) int64
	float32  func(params P) float32
	float64  func(params P) float64
	boolFn   func(params P) bool
	stringFn func(params P) string
}

type compiledEnum struct {
	spec    EnumSpec
	allowed map[string]struct{}
}

// Registry defines the closed node, binding, include-predicate, enum, and Lua
// bridge vocabulary used to validate, compile, and instantiate behavior trees.
//
// NewRegistry automatically registers the built-in structural nodes (Sequence,
// Selector, Succeeder, Not). Hosts register their own domain Go nodes, build-time
// parameter bindings, conditional include predicates, enum catalogs, and optional
// LuaBridge on the Registry before compiling TreeSets.
type Registry[B, E, P any] struct {
	nodes             map[string]*nodeRegistration
	nodesByType       map[reflect.Type]*nodeRegistration
	bindings          map[string]bindingResolver[P]
	includePredicates map[string]func(params P) bool
	enums             map[string]compiledEnum
	luaBridgeMu       sync.RWMutex
	luaBridge         *LuaBridge[B, E]
}

// NewRegistry creates a Registry pre-populated with the built-in structural
// nodes (Sequence, Selector, Succeeder, Not).
func NewRegistry[B, E, P any]() *Registry[B, E, P] {
	registry := &Registry[B, E, P]{
		nodes:             make(map[string]*nodeRegistration, 8),
		nodesByType:       make(map[reflect.Type]*nodeRegistration, 8),
		bindings:          make(map[string]bindingResolver[P]),
		includePredicates: make(map[string]func(params P) bool),
		enums:             make(map[string]compiledEnum),
	}
	registry.MustRegisterNode(&Sequence[B, E]{})
	registry.MustRegisterNode(&Selector[B, E]{})
	registry.MustRegisterNode(&Succeeder[B, E]{})
	registry.MustRegisterNode(&Not[B, E]{})
	return registry
}

// RegisterNode registers one native Go node prototype. Its name, shape
// (leaf/composite/decorator), and parameter fields are derived from the struct
// type by reflection.
func (registry *Registry[B, E, P]) RegisterNode(prototype Node[B, E]) error {
	return registry.RegisterNodeNamed("", prototype)
}

// MustRegisterNode calls RegisterNode and panics on error.
func (registry *Registry[B, E, P]) MustRegisterNode(prototype Node[B, E]) *Registry[B, E, P] {
	if err := registry.RegisterNode(prototype); err != nil {
		panic(err.Error())
	}
	return registry
}

// RegisterNodeNamed registers one native Go node prototype under an explicit
// type name (or its Go struct base name when name is empty).
func (registry *Registry[B, E, P]) RegisterNodeNamed(name string, prototype Node[B, E]) error {
	if prototype == nil {
		return fmt.Errorf("bt: cannot register nil node prototype")
	}
	registration, err := reflectNodeRegistration(name, prototype)
	if err != nil {
		return err
	}
	if _, exists := registry.nodes[registration.name]; exists {
		return &DuplicateNodeTypeError{Name: registration.name}
	}
	registry.nodes[registration.name] = registration
	registry.nodesByType[registration.goType] = registration
	return nil
}

// RegisterInt32Binding registers a named int32 build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterInt32Binding(name string, resolver func(params P) int32) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:    ParamKindInt32,
		int32Fn: resolver,
		resolve: func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

// RegisterInt64Binding registers a named int64 build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterInt64Binding(name string, resolver func(params P) int64) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:    ParamKindInt64,
		int64Fn: resolver,
		resolve: func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

// RegisterFloat32Binding registers a named float32 build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterFloat32Binding(name string, resolver func(params P) float32) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:    ParamKindFloat32,
		float32: resolver,
		resolve: func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

// RegisterFloat64Binding registers a named float64 build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterFloat64Binding(name string, resolver func(params P) float64) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:    ParamKindFloat64,
		float64: resolver,
		resolve: func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

// RegisterBoolBinding registers a named bool build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterBoolBinding(name string, resolver func(params P) bool) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:    ParamKindBool,
		boolFn:  resolver,
		resolve: func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

// RegisterStringBinding registers a named string build-time parameter binding.
func (registry *Registry[B, E, P]) RegisterStringBinding(name string, resolver func(params P) string) error {
	if err := registry.validateBindingRegistration(name, resolver == nil); err != nil {
		return err
	}
	registry.bindings[name] = bindingResolver[P]{
		kind:     ParamKindString,
		stringFn: resolver,
		resolve:  func(params P) reflect.Value { return reflect.ValueOf(resolver(params)) },
	}
	return nil
}

func (registry *Registry[B, E, P]) validateBindingRegistration(name string, isNil bool) error {
	if name == "" {
		return fmt.Errorf("bt: binding name must not be empty")
	}
	if isNil {
		return fmt.Errorf("bt: binding %q resolver must not be nil", name)
	}
	if _, exists := registry.bindings[name]; exists {
		return fmt.Errorf("bt: binding %q is already registered", name)
	}
	return nil
}

// RegisterIncludePredicate registers a named include_when predicate over P.
func (registry *Registry[B, E, P]) RegisterIncludePredicate(name string, predicate func(params P) bool) error {
	if name == "" {
		return fmt.Errorf("bt: include predicate name must not be empty")
	}
	if predicate == nil {
		return fmt.Errorf("bt: include predicate %q must not be nil", name)
	}
	if _, exists := registry.includePredicates[name]; exists {
		return fmt.Errorf("bt: include predicate %q is already registered", name)
	}
	registry.includePredicates[name] = predicate
	return nil
}

// RegisterEnum registers a named enum catalog usable by Lua leaf parameters.
func (registry *Registry[B, E, P]) RegisterEnum(spec EnumSpec) error {
	if _, exists := registry.enums[spec.Name]; exists {
		return fmt.Errorf("bt: enum %q is already registered", spec.Name)
	}
	allowed, err := validateEnumMembers(spec)
	if err != nil {
		return err
	}
	valuesCopy := append([]EnumValue(nil), spec.Values...)
	registry.enums[spec.Name] = compiledEnum{
		spec: EnumSpec{
			Name:        spec.Name,
			Description: spec.Description,
			Values:      valuesCopy,
		},
		allowed: allowed,
	}
	return nil
}

func validateEnumMembers(spec EnumSpec) (map[string]struct{}, error) {
	if spec.Name == "" {
		return nil, fmt.Errorf("bt: enum name must not be empty")
	}
	if len(spec.Values) == 0 {
		return nil, fmt.Errorf("bt: enum %q must declare at least one value", spec.Name)
	}
	allowed := make(map[string]struct{}, len(spec.Values))
	for _, member := range spec.Values {
		if member.Value == "" {
			return nil, fmt.Errorf("bt: enum %q contains an empty member value", spec.Name)
		}
		if _, duplicate := allowed[member.Value]; duplicate {
			return nil, fmt.Errorf("bt: enum %q declares duplicate value %q", spec.Name, member.Value)
		}
		allowed[member.Value] = struct{}{}
	}
	return allowed, nil
}

// SetLuaBridge configures the LuaBridge used to compile and execute Lua leaves
// in TreeSets built from this Registry.
func (registry *Registry[B, E, P]) SetLuaBridge(bridge *LuaBridge[B, E]) *Registry[B, E, P] {
	registry.luaBridgeMu.Lock()
	registry.luaBridge = bridge
	registry.luaBridgeMu.Unlock()
	return registry
}

// LuaBridge returns the configured LuaBridge, lazily creating a default bridge
// when none was explicitly set. Safe for concurrent callers.
func (registry *Registry[B, E, P]) LuaBridge() (*LuaBridge[B, E], error) {
	registry.luaBridgeMu.RLock()
	existing := registry.luaBridge
	registry.luaBridgeMu.RUnlock()
	if existing != nil {
		return existing, nil
	}
	registry.luaBridgeMu.Lock()
	defer registry.luaBridgeMu.Unlock()
	if registry.luaBridge != nil {
		return registry.luaBridge, nil
	}
	bridge, err := NewLuaBridge[B, E]()
	if err != nil {
		return nil, err
	}
	registry.luaBridge = bridge
	return bridge, nil
}

// NodeTypeNames returns every registered native node type name in sorted order.
func (registry *Registry[B, E, P]) NodeTypeNames() []string {
	return sortedKeys(registry.nodes)
}

// Bindings returns every registered binding name in sorted order.
func (registry *Registry[B, E, P]) Bindings() []string {
	return sortedKeys(registry.bindings)
}

// IncludePredicates returns every registered include_when predicate name in
// sorted order.
func (registry *Registry[B, E, P]) IncludePredicates() []string {
	return sortedKeys(registry.includePredicates)
}

// EnumNames returns every registered enum name in sorted order.
func (registry *Registry[B, E, P]) EnumNames() []string {
	return sortedKeys(registry.enums)
}

func (registry *Registry[B, E, P]) lookupEnum(name string) (compiledEnum, bool) {
	entry, ok := registry.enums[name]
	return entry, ok
}

func (registry *Registry[B, E, P]) isNativeNodeType(name string) bool {
	_, exists := registry.nodes[name]
	return exists
}

func reflectNodeRegistration(explicitName string, prototype any) (*nodeRegistration, error) {
	ptrType := reflect.TypeOf(prototype)
	if ptrType == nil || ptrType.Kind() != reflect.Pointer || ptrType.Elem().Kind() != reflect.Struct {
		return nil, fmt.Errorf("bt: node prototype must be a pointer to struct, got %T", prototype)
	}
	goType := ptrType.Elem()
	name := explicitName
	if name == "" {
		name = baseTypeName(goType.Name())
	}
	if name == "" {
		return nil, fmt.Errorf("bt: node prototype %T must have a non-empty type name", prototype)
	}
	registration := &nodeRegistration{
		name:   name,
		goType: goType,
		shape:  ShapeLeaf,
		params: map[string]paramField{},
	}
	for index := range goType.NumField() {
		field := goType.Field(index)
		if !field.IsExported() {
			continue
		}
		switch field.Name {
		case childrenFieldName:
			registration.shape = ShapeComposite
			registration.childrenIndex = index
			continue
		case childFieldName:
			registration.shape = ShapeDecorator
			registration.childIndex = index
			continue
		}
		kind, ok := paramKindOf(field.Type)
		if !ok {
			return nil, &UnsupportedParamKindError{
				NodeType: registration.name,
				Field:    field.Name,
				GoType:   field.Type.String(),
			}
		}
		key := paramKeyFor(field.Name)
		registration.params[key] = paramField{
			key:       key,
			fieldName: field.Name,
			index:     index,
			kind:      kind,
		}
		registration.paramKeys = append(registration.paramKeys, key)
	}
	slices.Sort(registration.paramKeys)
	return registration, nil
}

func baseTypeName(name string) string {
	base, _, _ := strings.Cut(name, "[")
	return base
}

func paramKindOf(goType reflect.Type) (ParamKind, bool) {
	switch goType.Kind() {
	case reflect.Int32:
		return ParamKindInt32, true
	case reflect.Int64:
		return ParamKindInt64, true
	case reflect.Float32:
		return ParamKindFloat32, true
	case reflect.Float64:
		return ParamKindFloat64, true
	case reflect.Bool:
		return ParamKindBool, true
	case reflect.String:
		return ParamKindString, true
	default:
		return "", false
	}
}

// paramKeyFor converts a Go field name to its JSON parameter key by lowercasing
// the leading run of uppercase letters ("Range" -> "range", "AggroRadius" ->
// "aggroRadius", "HPFloor" -> "hpFloor").
func paramKeyFor(fieldName string) string {
	runes := []rune(fieldName)
	upper := 0
	for upper < len(runes) && runes[upper] >= 'A' && runes[upper] <= 'Z' {
		upper++
	}
	if upper > 1 && upper < len(runes) {
		upper--
	}
	return strings.ToLower(string(runes[:upper])) + string(runes[upper:])
}
