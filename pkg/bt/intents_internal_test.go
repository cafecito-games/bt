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
		env: world,
		intents: intentBuffer[*env]{
			entries: make([]intentEntry[*env], 0, 4),
		},
	}

	var seen int
	intents := SessionIntents(session)
	intents.Read(func(e *env) { seen = e.applied })
	assert.Equal(t, 3, seen)

	apply := func(e *env) { e.applied++ }
	intents.Do(apply)
	assert.Len(t, session.intents.entries, 1)
	session.commitIntents()
	assert.Equal(t, 4, world.applied)

	var sink Intents[*env]
	allocs := testing.AllocsPerRun(100, func() {
		session.intents.reset()
		sink = SessionIntents(session)
		sink.Do(apply)
	})
	assert.Zero(t, allocs, "SessionIntents and Do must not allocate")
	assert.Len(t, session.intents.entries, 1)
}

func TestStageValueZeroAllocsAndReset(t *testing.T) {
	type payload struct {
		label string
		delta int32
	}
	type env struct {
		log []string
		sum int32
	}

	// Zero-value and nil-session Intents must be safe no-ops.
	var nilSession *LuaSession[Empty, *env]
	StageValue(SessionIntents(nilSession), int32(5), func(*env, int32) {
		t.Fatal("nil session intents must not invoke StageValue")
	})
	StageValue(Intents[*env]{}, int32(5), func(*env, int32) {
		t.Fatal("zero intents must not invoke StageValue")
	})

	world := &env{}
	session := &LuaSession[Empty, *env]{env: world}
	intents := SessionIntents(session)

	// Nil apply must be ignored.
	StageValue[(*env), int32](intents, 99, nil)
	assert.Empty(t, session.intents.entries)

	// Mixed Do + StageValue across distinct types must commit in exact FIFO order.
	intents.Do(func(e *env) { e.log = append(e.log, "do-1") })
	StageValue(intents, int32(10), func(e *env, n int32) {
		e.sum += n
		e.log = append(e.log, "int-10")
	})
	StageValue(intents, payload{label: "first", delta: 3}, func(e *env, p payload) {
		e.sum += p.delta
		e.log = append(e.log, "struct:"+p.label)
	})
	session.StageIntent(func(e *env) { e.log = append(e.log, "session-do-2") })
	StageValue(intents, int32(7), func(e *env, n int32) {
		e.sum += n
		e.log = append(e.log, "int-7")
	})
	StageValue(intents, "tag", func(e *env, s string) {
		e.log = append(e.log, "str:"+s)
	})

	session.commitIntents()
	assert.Equal(t, int32(20), world.sum)
	assert.Equal(t, []string{"do-1", "int-10", "struct:first", "session-do-2", "int-7", "str:tag"}, world.log)

	// Warm up one reset + stage + commit cycle, then assert steady-state 0 allocs.
	session.intents.reset()
	applyInt := func(e *env, n int32) { e.sum += n }
	applyStruct := func(e *env, p payload) { e.sum += p.delta }
	applyStr := func(e *env, _ string) { e.sum++ }
	applyFunc := func(e *env) { e.sum++ }

	warm := func() {
		session.intents.reset()
		handle := SessionIntents(session)
		handle.Do(applyFunc)
		StageValue(handle, int32(4), applyInt)
		StageValue(handle, payload{label: "steady", delta: 2}, applyStruct)
		StageValue(handle, "steady", applyStr)
		session.commitIntents()
	}
	warm()

	world.sum = 0
	allocs := testing.AllocsPerRun(100, warm)
	assert.Zero(t, allocs, "steady-state StageValue + Do + commit + reset must not allocate")
	assert.Equal(t, int32(101*8), world.sum) // AllocsPerRun runs 1 warmup + 100 measured iterations

	// Bursty staging above maxRetainedStagedIntents must drop oversized backing slices on reset.
	session.intents.reset()
	handle := SessionIntents(session)
	for i := range maxRetainedStagedIntents + 8 {
		StageValue(handle, int32(i), applyInt)
	}
	assert.Greater(t, cap(session.intents.entries), maxRetainedStagedIntents)
	session.intents.reset()
	assert.Nil(t, session.intents.entries)
	for _, queue := range session.intents.typedQueues {
		if intQueue, ok := queue.(*valueIntentQueue[*env, int32]); ok {
			assert.Nil(t, intQueue.items)
			assert.Zero(t, intQueue.head)
		}
	}
}
