package acp

// Testes do gravador de eventos (journal do turno) no ponto de emissão.

import (
	"sync"
	"testing"
)

// fakeRecorder acumula os eventos recebidos no ponto de emissão.
type fakeRecorder struct {
	mu  sync.Mutex
	evs []Event
}

func (f *fakeRecorder) RecordEvent(ev Event) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evs = append(f.evs, ev)
}

func (f *fakeRecorder) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.evs)
}

func TestSetEventRecorderReceivesEvents(t *testing.T) {
	// Client sem NewClient: o mapa de recorders nasce nil e SetEventRecorder
	// precisa inicializá-lo (clients de teste são montados na mão).
	c := &Client{}
	rec := &fakeRecorder{}

	c.SetEventRecorder("s1", rec)
	c.emitEvent(Event{Type: "message_chunk", SessionID: "s1", MessageChunk: &MessageChunk{Text: "oi"}})
	if rec.count() != 1 {
		t.Fatalf("recorder deveria ter recebido 1 evento, recebeu %d", rec.count())
	}

	// Outra sessão não é registrada por este recorder.
	c.emitEvent(Event{Type: "message_chunk", SessionID: "s2", MessageChunk: &MessageChunk{Text: "oi"}})
	if rec.count() != 1 {
		t.Fatalf("evento de outra sessão não deveria ser registrado: %d", rec.count())
	}

	// Sem SessionID não há journal a consultar (e não pode paniquear).
	c.emitEvent(Event{Type: "message_chunk", MessageChunk: &MessageChunk{Text: "oi"}})
	if rec.count() != 1 {
		t.Fatalf("evento sem sessão não deveria ser registrado: %d", rec.count())
	}

	// nil remove o recorder da sessão.
	c.SetEventRecorder("s1", nil)
	c.emitEvent(Event{Type: "message_chunk", SessionID: "s1", MessageChunk: &MessageChunk{Text: "depois"}})
	if rec.count() != 1 {
		t.Fatalf("após remover o recorder nenhum evento deveria chegar: %d", rec.count())
	}
}
