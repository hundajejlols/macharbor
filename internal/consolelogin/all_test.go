package consolelogin

import "testing"

func TestAllIsACopy(t *testing.T) {
	s := NewMemory()
	if err := s.SetLinux(MachineKey("lab"), "anna"); err != nil {
		t.Fatal(err)
	}
	all := s.All()
	if len(all) != 1 || all["machine:lab"].User != "anna" {
		t.Fatalf("%+v", all)
	}
	delete(all, "machine:lab")
	if len(s.All()) != 1 {
		t.Fatal("the caller changed the store")
	}
}
