package scope

import "testing"

func TestRoots(t *testing.T) {
	if got := ForUser("u1").String(); got != "user=u1/" {
		t.Fatalf("ForUser = %q", got)
	}
	if got := Root().String(); got != "" {
		t.Fatalf("Root = %q", got)
	}
}

func TestEnterParentRoundTrip(t *testing.T) {
	s := ForUser("u1").Enter("app", "a1").Enter("agent", "support").Enter("session", "s1")
	if got := s.String(); got != "user=u1/app=a1/agent=support/session=s1/" {
		t.Fatalf("chain = %q", got)
	}
	if got := s.Parent().Parent().Parent().String(); got != "user=u1/" {
		t.Fatalf("parent x3 = %q", got)
	}
	if got := Root().Parent().String(); got != "" {
		t.Fatalf("root parent = %q", got)
	}
}

func TestLeafAccessors(t *testing.T) {
	s := ForUser("u1").Enter("app", "a1")
	if s.ID() != "a1" || s.Type() != "app" {
		t.Fatalf("leaf = %q %q", s.Type(), s.ID())
	}
	if Root().ID() != "" || Root().Type() != "" {
		t.Fatal("root leaf should be empty")
	}
}

func TestGetScansUp(t *testing.T) {
	s := ForUser("u1").Enter("app", "a1").Enter("session", "s1")
	if id, ok := s.Get("user"); !ok || id != "u1" {
		t.Fatalf("Get(user) = %q %v", id, ok)
	}
	if id, ok := s.Get("app"); !ok || id != "a1" {
		t.Fatalf("Get(app) = %q %v", id, ok)
	}
	if _, ok := s.Get("agent"); ok {
		t.Fatal("Get(agent) should miss")
	}
	if _, ok := Root().Get("user"); ok {
		t.Fatal("Get on root should miss")
	}
}

func TestRequire(t *testing.T) {
	full := ForUser("u1").Enter("app", "a1").Enter("agent", "g").Enter("session", "s1")
	if err := full.Require("user", "app", "agent", "session"); err != nil {
		t.Fatalf("full scope should pass: %v", err)
	}
	partial := ForUser("u1").Enter("app", "a1")
	if err := partial.Require("user", "app", "agent", "session"); err == nil {
		t.Fatal("partial scope should fail")
	}
}
