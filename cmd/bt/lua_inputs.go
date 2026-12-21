// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/cafecito-games/bt/pkg/bt"
)

// A repeated path flag must not silently select the last of multiple inputs.
func singleInputPath(target *string) func(string) error {
	return func(path string) error {
		if path == "" {
			return errors.New("expected a non-empty path")
		}
		if *target != "" {
			return errors.New("specify this flag only once")
		}
		*target = path
		return nil
	}
}

const (
	maxLuaDeclarationBytes = 1 << 20
	maxLuaDeclarationDepth = 128
)

// Limit each authoring input before the recursive document readers construct
// paths or allocate nested records. This applies equally to files and stdin.
func (app *cliApp) readLuaDeclaration(path string) ([]byte, error) {
	input := app.stdin
	if path != "-" {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer func() { _ = file.Close() }()
		input = file
	}
	data, err := io.ReadAll(io.LimitReader(input, maxLuaDeclarationBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", path, err)
	}
	if len(data) > maxLuaDeclarationBytes {
		return nil, fmt.Errorf("%s exceeds %d bytes", path, maxLuaDeclarationBytes)
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	depth := 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return data, nil
		}
		if err != nil {
			return nil, fmt.Errorf("decoding %s: %w", path, err)
		}
		switch token {
		case json.Delim('{'), json.Delim('['):
			depth++
			if depth > maxLuaDeclarationDepth {
				return nil, fmt.Errorf("%s exceeds nesting depth %d", path, maxLuaDeclarationDepth)
			}
		case json.Delim('}'), json.Delim(']'):
			depth--
		}
	}
}

func (app *cliApp) loadLuaAPI(path string, allowDynamicMemory bool) (bt.LuaLeafAPISpec, error) {
	if path == "" {
		registry, err := newCLIRegistry(allowDynamicMemory)
		if err != nil {
			return bt.LuaLeafAPISpec{}, err
		}
		return registry.LuaLeafAPIMetadata()
	}
	data, err := app.readLuaDeclaration(path)
	if err != nil {
		return bt.LuaLeafAPISpec{}, err
	}
	return bt.DecodeLuaLeafAPISpec(data, path)
}

func (app *cliApp) loadLuaManifest(path string) (bt.LuaLeafDescriptor, error) {
	data, err := app.readLuaDeclaration(path)
	if err != nil {
		return bt.LuaLeafDescriptor{}, err
	}
	return bt.DecodeLuaLeafManifest(data, path)
}

func (app *cliApp) loadLuaTree(path string) (*bt.TreeDocument, error) {
	data, err := app.readLuaDeclaration(path)
	if err != nil {
		return nil, err
	}
	return bt.DecodeLuaTreeDeclarations(data, path)
}
