package localfs

// fsHook observes ordered persistence events and may inject a fault at any
// boundary for deterministic crash/durability testing.
type fsHook func(event string) error

type hooksKey struct{}
