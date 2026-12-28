package postgres

import "testing"

func TestPoolSettings(t *testing.T) {
	if pool, err := Open(""); pool != nil || err != nil {
		t.Fatal("unexpected preview pool")
	}
	pool, err := Open("postgres://localhost/test")
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if maxOpen := pool.Stats().MaxOpenConnections; maxOpen != 20 {
		t.Errorf("unexpected open connection limit %d", maxOpen)
	}
}
