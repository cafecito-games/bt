// Copyright (c) 2026 Cafecito Games LLC
// SPDX-License-Identifier: MIT

package bt

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestSessionBlackboardWriterZeroAllocs(t *testing.T) {
	type board struct {
		count int
	}

	var nilSession *LuaSession[board, Empty]
	nilWriter := SessionBlackboardWriter(nilSession)
	nilWriter.Read(func(*board) { t.Fatal("nil session writer must not invoke Read") })
	nilWriter.Update(func(*board) { t.Fatal("nil session writer must not invoke Update") })

	staged := board{}
	session := &LuaSession[board, Empty]{
		stagedBlackboard: &staged,
	}

	var readCount int
	writer := SessionBlackboardWriter(session)
	writer.Read(func(b *board) { readCount = b.count })
	assert.Zero(t, readCount)
	assert.False(t, session.blackboardDirty)

	writer.Update(func(b *board) { b.count++ })
	assert.Equal(t, 1, staged.count)
	assert.True(t, session.blackboardDirty)

	var sink BlackboardWriter[board]
	allocs := testing.AllocsPerRun(100, func() {
		session.blackboardDirty = false
		sink = SessionBlackboardWriter(session)
		sink.Update(func(b *board) { b.count++ })
	})
	assert.Zero(t, allocs, "SessionBlackboardWriter and Update must not allocate")
	assert.True(t, session.blackboardDirty)
}

func TestSessionIntentsZeroAllocs(t *testing.T) {
	type env struct {
		applied int
	}

	var nilSession *LuaSession[Empty, *env]
	nilIntents := SessionIntents(nilSession)
	nilIntents.Read(func(*env) { t.Fatal("nil session intents must not invoke Read") })
	nilIntents.Do(func(*env) { t.Fatal("nil session intents must not invoke Do") })

	world := &env{applied: 3}
	session := &LuaSession[Empty, *env]{
		env:           world,
		stagedIntents: make([]func(*env), 0, 4),
	}

	var seen int
	intents := SessionIntents(session)
	intents.Read(func(e *env) { seen = e.applied })
	assert.Equal(t, 3, seen)

	apply := func(e *env) { e.applied++ }
	intents.Do(apply)
	assert.Len(t, session.stagedIntents, 1)
	session.commitIntents()
	assert.Equal(t, 4, world.applied)

	var sink Intents[*env]
	allocs := testing.AllocsPerRun(100, func() {
		session.stagedIntents = session.stagedIntents[:0]
		sink = SessionIntents(session)
		sink.Do(apply)
	})
	assert.Zero(t, allocs, "SessionIntents and Do must not allocate")
	assert.Len(t, session.stagedIntents, 1)
}
