// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"fmt"

	"github.com/cafecito-games/luascript/pkg/analysis"
)

func (p *luaProfileProjector) memoryKeySets(policy string) (map[string]analysis.KeySet, error) {
	var fallback string
	switch policy {
	case MemoryPolicyStrict.String():
		fallback = analysis.KeyFallbackClosed
	case MemoryPolicyBoundedDynamic.String():
		fallback = analysis.KeyFallbackDynamic
	default:
		return nil, fmt.Errorf("bt: unsupported memory_policy %q", policy)
	}
	sets := map[string]analysis.KeySet{
		"State":  {Fallback: fallback},
		"Shared": {Fallback: fallback},
	}
	// queryDocs exposes read only on host-backed blackboards. There set
	// writes tagged fields, never dynamic script memory.
	methods := p.names["blackboard"]
	if methods["read"] && methods["set"] {
		sets["Host"] = analysis.KeySet{Fallback: analysis.KeyFallbackClosed}
	}
	return sets, nil
}

func (p *luaProfileProjector) bindMemory(path, method string, signature *analysis.Signature) error {
	var set string
	switch path {
	case "state.get", "state.set", "state.clear":
		set = "State"
	case "blackboard.custom.get", "blackboard.custom.set", "blackboard.custom.clear":
		set = "Shared"
	case "blackboard.get", "blackboard.set", "blackboard.clear":
		if p.names["blackboard"]["read"] {
			if method != "set" {
				return fmt.Errorf("bt: %s conflicts with host blackboard.read", path)
			}
			set = "Host"
		} else {
			set = "Shared"
		}
	default:
		return nil
	}
	params := signature.Params
	arity := 1
	if method == "set" {
		arity = 2
	}
	if len(params) != arity || params[0].Type.Name != analysis.TypeString || params[0].Optional || params[arity-1].Optional {
		return fmt.Errorf("bt: %s requires %d parameters starting with a string key", path, arity)
	}
	params[0].Type = analysis.KeyType(set)
	value := analysis.ValueOfType(params[0].Name)
	if set != "Host" {
		// An unset memory key reads as nil, and writing nil clears it.
		value = analysis.OptionalType(value)
	}
	switch method {
	case "get":
		signature.Returns[0] = value
	case "set":
		params[1].Type = value
	}
	return nil
}
