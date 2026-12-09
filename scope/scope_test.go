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

func TestSetReplacesInPlace(t *testing.T) {
	s := ForUser("u1").Enter("app", "a1").Enter("agent", "g")
	got := s.Set("app", "a2")
	if want := "user=u1/app=a2/agent=g/"; got.String() != want {
		t.Fatalf("Set(app) = %q, want %q", got.String(), want)
	}
	if id, _ := got.Get("app"); id != "a2" {
		t.Fatalf("Get(app) = %q after Set", id)
	}
}

func TestSetAppendsWhenAbsent(t *testing.T) {
	s := ForUser("u1").Enter("agent", "g")
	got := s.Set("workspace", "w1")
	if want := "user=u1/agent=g/workspace=w1/"; got.String() != want {
		t.Fatalf("Set(workspace) = %q, want %q", got.String(), want)
	}
}

func TestParseRoundTrip(t *testing.T) {
	s := ForUser("u1").Enter("app", "a1").Enter("agent", "g").Enter(Segment("workspace"), "w1")
	back, err := Parse(s.String())
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if back.String() != s.String() {
		t.Fatalf("round trip = %q, want %q", back.String(), s.String())
	}
}

func TestParseRejectsMalformed(t *testing.T) {
	for _, bad := range []string{"user=u1", "user=u1/app", "user=/", "=u1/", "user=u1//"} {
		if _, err := Parse(bad); err == nil {
			t.Fatalf("Parse(%q) should fail", bad)
		}
	}
	if _, err := Parse(""); err != nil {
		t.Fatalf("Parse(\"\") should be Root: %v", err)
	}
}
