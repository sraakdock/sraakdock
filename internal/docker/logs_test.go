package docker

import "testing"

func TestNewestOrdersLogsByTime(t *testing.T) {
	// As Docker returns them: one container after another.
	in := "2026-01-01T10:00:02.000000000Z old stops\n2026-01-01T09:00:00.000000000Z older\n" +
		"2026-01-01T10:00:01.000000000Z new starts\n2026-01-01T10:00:03.000000000Z new serves\n"
	want := "2026-01-01T10:00:01.000000000Z new starts\n2026-01-01T10:00:02.000000000Z old stops\n2026-01-01T10:00:03.000000000Z new serves\n"
	if got := newest(in, 3); got != want {
		t.Fatalf("got %q", got)
	}
	if newest("", 3) != "" {
		t.Fatal("no logs")
	}
}
