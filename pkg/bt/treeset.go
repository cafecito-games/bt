// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
)

// CompileOptions configures TreeSet compilation and overlay behavior.
type CompileOptions struct {
	// SharedBlackboardKeys optionally supplies per-tree shared blackboard memory
	// key declarations keyed by document source label (when not declared inline
	// on TreeDocument.SharedBlackboardKeys).
	SharedBlackboardKeys map[string][]MemoryKeyDeclaration
	// LuaLeaves supplies custom Lua leaf descriptors available to trees in the set.
	LuaLeaves []LuaLeafDescriptor
	// Limits bounds structural size (MaxNodes, MaxDepth) for each compiled tree.
	Limits TreeCompileLimits
	// StrictAuthored, when used with Overlay, forbids shadowing any tree in the
	// base TreeSet and requires each overlaid document's top-level name to match
	// its map key.
	StrictAuthored bool
	// AllowBaseReplacement, when used with Overlay alongside StrictAuthored,
	// permits an overlaid document to replace a tree of the same name in the
	// base TreeSet while keeping the requirement that its top-level name match
	// its map key.
	//
	// It exists for a host whose base set is a default its own content is meant
	// to override, rather than a contract that content must not touch. The
	// resulting set reports what was replaced through TreeSet.ReplacedNames, so
	// a host can record the override instead of discovering it from behavior.
	//
	// It has no effect without StrictAuthored, which is what forbids
	// replacement in the first place.
	AllowBaseReplacement bool
}

// TreeSet is an immutable, validated set of compiled behavior tree documents
// and precompiled Lua leaves safe for concurrent readers.
type TreeSet[B, E, P any] struct {
	registry  *Registry[B, E, P]
	trees     map[string]*compiledTree[B, E, P]
	names     []string
	luaLeaves map[string]*compiledLuaLeaf[B, E]
	luaTypes  []string
	replaced  []string
}

// ReplacedNames reports, in sorted order, the names this set's overlaid
// documents took over from the set they were layered onto.
//
// It is empty for a set that was compiled rather than overlaid, and for an
// overlay that added only new names. A host that permits replacement through
// CompileOptions.AllowBaseReplacement reads it to record which of its defaults
// the content it loaded is standing in for.
func (set *TreeSet[B, E, P]) ReplacedNames() []string {
	if set == nil {
		return nil
	}
	return slices.Clone(set.replaced)
}

// TreeSetSources reports the *.json file names in dir of fsys in sorted order.
func TreeSetSources(fsys fs.FS, dir string) ([]string, error) {
	entries, err := fs.ReadDir(fsys, dir)
	if err != nil {
		return nil, fmt.Errorf("bt: reading tree documents: %w", err)
	}
	sources := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".json" {
			continue
		}
		sources = append(sources, entry.Name())
	}
	slices.Sort(sources)
	return sources, nil
}

// CompileTreeSet compiles a complete set of in-memory tree documents and
// optional Lua leaf descriptors against registry. Nothing partial is returned
// on error.
func (registry *Registry[B, E, P]) CompileTreeSet(
	documents map[string][]byte,
	options CompileOptions,
) (*TreeSet[B, E, P], error) {
	for _, key := range sortedKeys(options.SharedBlackboardKeys) {
		if _, exists := documents[key]; !exists {
			return nil, &MemoryDeclarationError{
				Scope:  "behavior tree shared_blackboard_keys",
				Source: key,
				Reason: "shared_blackboard_keys declared for unknown tree document",
			}
		}
	}
	compiledLeaves, luaTypes, err := registry.compileLuaLeaves(options.LuaLeaves)
	if err != nil {
		return nil, err
	}
	trees := make(map[string]*compiledTree[B, E, P], len(documents))
	names := make([]string, 0, len(documents))
	for _, source := range sortedKeys(documents) {
		tree, compileErr := registry.compileTreeDocument(
			documents[source],
			source,
			compiledLeaves,
			options.SharedBlackboardKeys[source],
			options.Limits,
		)
		if compileErr != nil {
			return nil, compileErr
		}
		if existing, duplicate := trees[tree.document.Name]; duplicate {
			return nil, &DuplicateTreeNameError{
				Name:   tree.document.Name,
				First:  existing.source,
				Second: source,
			}
		}
		trees[tree.document.Name] = tree
		names = append(names, tree.document.Name)
	}
	slices.Sort(names)
	return &TreeSet[B, E, P]{
		registry:  registry,
		trees:     trees,
		names:     names,
		luaLeaves: compiledLeaves,
		luaTypes:  luaTypes,
	}, nil
}

// LoadTreeSet compiles every *.json tree document in dir of fsys (and optional
// Lua leaves from luaDir when non-empty).
func (registry *Registry[B, E, P]) LoadTreeSet(fsys fs.FS, treesDir string, luaDir string) (*TreeSet[B, E, P], error) {
	var luaLeaves []LuaLeafDescriptor
	if luaDir != "" {
		loaded, err := LoadLuaLeafDescriptors(fsys, luaDir)
		if err != nil {
			return nil, err
		}
		luaLeaves = loaded
	}
	sources, err := TreeSetSources(fsys, treesDir)
	if err != nil {
		return nil, err
	}
	documents := make(map[string][]byte, len(sources))
	for _, source := range sources {
		data, readErr := fs.ReadFile(fsys, joinFSPath(treesDir, source))
		if readErr != nil {
			return nil, fmt.Errorf("bt: reading tree document %s: %w", source, readErr)
		}
		documents[source] = data
	}
	return registry.CompileTreeSet(documents, CompileOptions{LuaLeaves: luaLeaves})
}

// Overlay compiles an immutable TreeSet layered onto base, merging Lua leaves
// and validating all trees together. When options.StrictAuthored is true,
// overlaid trees may not shadow any tree name present in base and each
// document's top-level name must match its map key; options.AllowBaseReplacement
// permits the shadowing while keeping the name requirement.
func (base *TreeSet[B, E, P]) Overlay(
	documents map[string][]byte,
	options CompileOptions,
) (*TreeSet[B, E, P], error) {
	if base == nil || base.registry == nil {
		return nil, fmt.Errorf("bt: cannot overlay onto a nil TreeSet")
	}
	registry := base.registry
	for _, key := range sortedKeys(options.SharedBlackboardKeys) {
		if _, exists := documents[key]; !exists {
			return nil, &MemoryDeclarationError{
				Scope:  "behavior tree shared_blackboard_keys",
				Source: key,
				Reason: "shared_blackboard_keys declared for unknown tree document",
			}
		}
	}
	overlayLeaves, _, err := registry.compileLuaLeaves(options.LuaLeaves)
	if err != nil {
		return nil, err
	}

	mergedLeaves := make(map[string]*compiledLuaLeaf[B, E], len(base.luaLeaves)+len(overlayLeaves))
	maps.Copy(mergedLeaves, base.luaLeaves)
	maps.Copy(mergedLeaves, overlayLeaves)
	luaTypes := sortedKeys(mergedLeaves)

	overlayTrees := make(map[string]*compiledTree[B, E, P], len(documents))
	for _, source := range sortedKeys(documents) {
		if options.StrictAuthored && !options.AllowBaseReplacement {
			if _, reserved := base.trees[source]; reserved {
				return nil, &ReservedTreeNameError{Source: source, Name: source}
			}
		}
		tree, compileErr := registry.compileTreeDocument(
			documents[source],
			source,
			mergedLeaves,
			options.SharedBlackboardKeys[source],
			options.Limits,
		)
		if compileErr != nil {
			return nil, compileErr
		}
		if options.StrictAuthored {
			if tree.document.Name != source {
				return nil, &TreeNameMismatchError{
					Source:   source,
					Expected: source,
					Actual:   tree.document.Name,
				}
			}
			if _, reserved := base.trees[tree.document.Name]; reserved && !options.AllowBaseReplacement {
				return nil, &ReservedTreeNameError{Source: source, Name: tree.document.Name}
			}
		}
		if existing, duplicate := overlayTrees[tree.document.Name]; duplicate {
			return nil, &DuplicateTreeNameError{
				Name:   tree.document.Name,
				First:  existing.source,
				Second: source,
			}
		}
		overlayTrees[tree.document.Name] = tree
	}

	mergedTrees := make(map[string]*compiledTree[B, E, P], len(base.trees)+len(overlayTrees))
	replacedNames := make([]string, 0, len(overlayTrees))
	for _, name := range base.names {
		if replacement, replaced := overlayTrees[name]; replaced {
			mergedTrees[name] = replacement
			replacedNames = append(replacedNames, name)
			continue
		}
		baseTree := base.trees[name]
		if len(overlayLeaves) == 0 {
			mergedTrees[name] = baseTree
			continue
		}
		root, recompileErr := registry.compileNode(baseTree.document.Root, baseTree.source, "root", mergedLeaves, nil, 1)
		if recompileErr != nil {
			return nil, locateTreeError(baseTree.raw, baseTree.source, recompileErr)
		}
		labels, labelErr := collectLabels(root, baseTree.source)
		if labelErr != nil {
			return nil, locateTreeError(baseTree.raw, baseTree.source, labelErr)
		}
		mergedTrees[name] = &compiledTree[B, E, P]{
			document:           baseTree.document,
			source:             baseTree.source,
			raw:                baseTree.raw,
			root:               root,
			labels:             labels,
			sharedMemorySchema: baseTree.sharedMemorySchema,
		}
	}
	maps.Copy(mergedTrees, overlayTrees)

	return &TreeSet[B, E, P]{
		registry:  registry,
		trees:     mergedTrees,
		names:     sortedKeys(mergedTrees),
		luaLeaves: mergedLeaves,
		luaTypes:  luaTypes,
		replaced:  replacedNames,
	}, nil
}

// Names returns every tree name in the set, sorted.
func (set *TreeSet[B, E, P]) Names() []string { return slices.Clone(set.names) }

// LuaLeafTypes returns every Lua leaf type declared in the set, sorted.
func (set *TreeSet[B, E, P]) LuaLeafTypes() []string { return slices.Clone(set.luaTypes) }

// ContainsLuaLeaves reports whether the set declares any Lua leaves.
func (set *TreeSet[B, E, P]) ContainsLuaLeaves() bool { return len(set.luaLeaves) > 0 }

// LuaLeafDescriptor returns a cloned copy of the declared Lua leaf descriptor.
func (set *TreeSet[B, E, P]) LuaLeafDescriptor(leafType string) (LuaLeafDescriptor, bool) {
	compiled, ok := set.luaLeaves[leafType]
	if !ok {
		return LuaLeafDescriptor{}, false
	}
	return LuaLeafDescriptor{
		Type:       compiled.descriptor.Type,
		APIVersion: compiled.descriptor.APIVersion,
		Params:     slices.Clone(compiled.descriptor.Params),
		StateKeys:  cloneMemoryKeyDeclarations(compiled.descriptor.StateKeys),
		Source:     bytes.Clone(compiled.descriptor.Source),
		SourceName: compiled.descriptor.SourceName,
	}, true
}

// LuaLeafDescriptors returns cloned copies of every Lua leaf descriptor in the
// set, sorted by leaf type.
func (set *TreeSet[B, E, P]) LuaLeafDescriptors() []LuaLeafDescriptor {
	if len(set.luaTypes) == 0 {
		return nil
	}
	descriptors := make([]LuaLeafDescriptor, 0, len(set.luaTypes))
	for _, leafType := range set.luaTypes {
		if descriptor, ok := set.LuaLeafDescriptor(leafType); ok {
			descriptors = append(descriptors, descriptor)
		}
	}
	return descriptors
}

// Document returns one tree's parsed document. Callers must treat it as read-only.
func (set *TreeSet[B, E, P]) Document(name string) (*TreeDocument, error) {
	tree, err := set.lookup(name)
	if err != nil {
		return nil, err
	}
	return tree.document, nil
}

// Source returns one tree's source label.
func (set *TreeSet[B, E, P]) Source(name string) (string, error) {
	tree, err := set.lookup(name)
	if err != nil {
		return "", err
	}
	return tree.source, nil
}

// RawDocument returns a copy of one tree's original JSON bytes.
func (set *TreeSet[B, E, P]) RawDocument(name string) ([]byte, error) {
	tree, err := set.lookup(name)
	if err != nil {
		return nil, err
	}
	return bytes.Clone(tree.raw), nil
}

// SharedBlackboardKeys returns a cloned slice of one tree's declared shared
// blackboard memory keys in sorted order, or nil when none are declared.
func (set *TreeSet[B, E, P]) SharedBlackboardKeys(name string) ([]MemoryKeyDeclaration, error) {
	tree, err := set.lookup(name)
	if err != nil {
		return nil, err
	}
	if tree.sharedMemorySchema == nil || len(tree.sharedMemorySchema.orderedKeys) == 0 {
		return nil, nil
	}
	declarations := make([]MemoryKeyDeclaration, 0, len(tree.sharedMemorySchema.orderedKeys))
	for _, key := range tree.sharedMemorySchema.orderedKeys {
		declaration := tree.sharedMemorySchema.keys[key]
		declarations = append(declarations, MemoryKeyDeclaration{
			Name:    declaration.Name,
			Type:    declaration.Type,
			Default: tree.sharedMemorySchema.declaredDefault(key),
		})
	}
	return declarations, nil
}

// Labels returns every labeled node of one tree in document order.
func (set *TreeSet[B, E, P]) Labels(name string) ([]LabeledNode, error) {
	tree, err := set.lookup(name)
	if err != nil {
		return nil, err
	}
	return slices.Clone(tree.labels), nil
}

// Build instantiates a fresh node graph for the named tree and build parameters.
func (set *TreeSet[B, E, P]) Build(name string, params P) (Node[B, E], error) {
	return set.build(name, params, nil)
}

// MustBuild calls Build and panics on error. Intended for tests and fixed fixtures.
func (set *TreeSet[B, E, P]) MustBuild(name string, params P) Node[B, E] {
	node, err := set.Build(name, params)
	if err != nil {
		panic("bt: building tree " + name + ": " + err.Error())
	}
	return node
}

// BuildTraced instantiates the named tree with every node wrapped in a
// behavior-neutral tracing decorator that reports to hook.
func (set *TreeSet[B, E, P]) BuildTraced(name string, params P, hook TraceHook[B, E]) (Node[B, E], error) {
	if hook == nil {
		return nil, ErrNilTraceHook
	}
	return set.build(name, params, func(compiled *compiledNode[B, E, P], node Node[B, E]) Node[B, E] {
		return &tracedNode[B, E]{path: compiled.nodePath, hook: hook, child: node}
	})
}

func (set *TreeSet[B, E, P]) lookup(name string) (*compiledTree[B, E, P], error) {
	tree, known := set.trees[name]
	if !known {
		return nil, &UnknownTreeError{Name: name, Known: set.Names()}
	}
	return tree, nil
}

func (set *TreeSet[B, E, P]) build(name string, params P, decorate nodeDecorator[B, E, P]) (Node[B, E], error) {
	tree, err := set.lookup(name)
	if err != nil {
		return nil, err
	}
	root, included, err := tree.root.buildNode(set.registry, params, decorate, tree.sharedMemorySchema)
	if err != nil {
		return nil, err
	}
	if !included {
		return nil, &RootExcludedError{Source: tree.source, Predicate: tree.root.include}
	}
	return root, nil
}
