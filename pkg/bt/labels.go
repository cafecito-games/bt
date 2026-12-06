// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

// LabeledNode is one node a tree document names with a stable label.
// Path matches the document path reported by TraceHook and loader errors.
type LabeledNode struct {
	Label    string `json:"label"`
	Path     string `json:"path"`
	NodeType string `json:"node_type"`
}

func collectLabels[B, E, P any](root *compiledNode[B, E, P], source string) ([]LabeledNode, error) {
	var labels []LabeledNode
	seen := map[string]string{}
	var walk func(node *compiledNode[B, E, P]) error
	walk = func(node *compiledNode[B, E, P]) error {
		if node == nil {
			return nil
		}
		if node.label != "" {
			if first, duplicate := seen[node.label]; duplicate {
				return &DuplicateLabelError{
					Source: source,
					Label:  node.label,
					First:  first,
					Second: node.nodePath,
				}
			}
			seen[node.label] = node.nodePath
			labels = append(labels, LabeledNode{
				Label:    node.label,
				Path:     node.nodePath,
				NodeType: node.typeName(),
			})
		}
		for _, child := range node.children {
			if err := walk(child); err != nil {
				return err
			}
		}
		return walk(node.child)
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return labels, nil
}
