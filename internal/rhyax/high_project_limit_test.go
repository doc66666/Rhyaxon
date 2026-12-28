package rhyax

import "testing"

func TestHighProjectLimit(t *testing.T) {
	m := &ChatModel{deep: true, worker: "deepseek-flash", effort: "high"}
	for _, effort := range []string{"high", "max"} {
		m.effort = effort
		if got := m.taskOutputLimit(false, true); got != 32768 {
			t.Fatalf("%s project output = %d", effort, got)
		}
		if got := m.taskOutputLimit(true, false); got != 16384 {
			t.Fatalf("simple output = %d", got)
		}
	}
	limit := m.taskOutputLimit(false, true)
	if got := m.windowFor(m.worker, 32768, limit).output; got != 8192 {
		t.Fatalf("small window output = %d", got)
	}
	m.profiles = map[string]modelCapacity{m.worker: {Window: 200000, Output: 12000}}
	if got := m.windowFor(m.worker, 0, limit).output; got != 12000 {
		t.Fatalf("provider output = %d", got)
	}
	m.effort = "medium"
	if got := m.taskOutputLimit(false, true); got != 16384 {
		t.Fatalf("medium effort output = %d", got)
	}
	m.worker, m.effort = "local-alias", "high"
	if got := m.taskOutputLimit(false, true); got != 16384 {
		t.Fatalf("unknown model output = %d", got)
	}
}
