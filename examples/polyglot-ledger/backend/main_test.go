package main

import "testing"

func TestStoreStartsEmpty(t *testing.T) {
	store := &Store{}
	if len(store.transfers) != 0 {
		t.Fatalf("expected empty store")
	}
}
