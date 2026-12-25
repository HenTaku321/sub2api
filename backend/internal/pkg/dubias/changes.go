package dubias

import "sync"

// ChangeSignal broadcasts invalidations, not the data itself. Taking the
// revision and channel together also covers changes between browser requests.
// The zero value is ready for use.
type ChangeSignal struct {
	mu       sync.Mutex
	revision uint64
	changed  chan struct{}
}

func (s *ChangeSignal) Watch() (uint64, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.changed == nil {
		s.changed = make(chan struct{})
	}
	return s.revision, s.changed
}

func (s *ChangeSignal) Notify() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revision++
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

func ReferenceChanges() (uint64, <-chan struct{}) { return references.changes.Watch() }
