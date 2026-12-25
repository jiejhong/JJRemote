package main

import "testing"

func TestDataLock(t *testing.T) {
	path := t.TempDir()
	unlock, e := lockData(path)
	if e != nil {
		t.Fatal(e)
	}
	if other, e := lockData(path); e == nil {
		other()
		unlock()
		t.Fatal("second gateway accepted same data directory")
	}
	unlock()
	again, e := lockData(path)
	if e != nil {
		t.Fatal(e)
	}
	again()
}
