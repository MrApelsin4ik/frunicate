package conference

import "testing"

// The rule differs by conference type and is easy to get wrong, so it is
// pinned directly: an equal conference has no ceiling; an owner-run one
// forbids P2P by default and otherwise applies the owner's ceiling.
func TestP2PLimit(t *testing.T) {
	t.Run("equal conference has no ceiling", func(t *testing.T) {
		p := Policy{Limited: false}
		allowed, height, fps := p.P2PLimit()
		if !allowed || height != MaxP2PHeight || fps != MaxP2PFPS {
			t.Fatalf("equal conference = %v %d %d, want true %d %d",
				allowed, height, fps, MaxP2PHeight, MaxP2PFPS)
		}
	})

	t.Run("owner conference forbids P2P by default", func(t *testing.T) {
		p := Policy{Limited: true, OwnerID: 1}
		p.Settings = Settings{P2PBroadcast: false, P2PMaxHeight: 720, P2PMaxFPS: 30}
		allowed, _, _ := p.P2PLimit()
		if allowed {
			t.Fatal("P2P must be disallowed until the owner enables it")
		}
	})

	t.Run("owner conference applies the owner ceiling", func(t *testing.T) {
		p := Policy{Limited: true, OwnerID: 1}
		p.Settings = Settings{P2PBroadcast: true, P2PMaxHeight: 1080, P2PMaxFPS: 30}
		allowed, height, fps := p.P2PLimit()
		if !allowed || height != 1080 || fps != 30 {
			t.Fatalf("got %v %d %d, want true 1080 30", allowed, height, fps)
		}
	})
}

func TestSettingsValid(t *testing.T) {
	base := Settings{DefaultRights: DefaultPermissions, BroadcastLimit: 1, P2PMaxHeight: 720, P2PMaxFPS: 30}
	if !base.Valid() {
		t.Fatal("default-shaped settings must be valid")
	}
	cases := []struct {
		name string
		edit func(*Settings)
		ok   bool
	}{
		{"height at floor", func(s *Settings) { s.P2PMaxHeight = MinP2PHeight }, true},
		{"height at ceiling", func(s *Settings) { s.P2PMaxHeight = MaxP2PHeight }, true},
		{"height too small", func(s *Settings) { s.P2PMaxHeight = MinP2PHeight - 1 }, false},
		{"height too large", func(s *Settings) { s.P2PMaxHeight = MaxP2PHeight + 1 }, false},
		{"fps at floor", func(s *Settings) { s.P2PMaxFPS = MinP2PFPS }, true},
		{"fps at ceiling", func(s *Settings) { s.P2PMaxFPS = MaxP2PFPS }, true},
		{"fps too small", func(s *Settings) { s.P2PMaxFPS = MinP2PFPS - 1 }, false},
		{"fps too large", func(s *Settings) { s.P2PMaxFPS = MaxP2PFPS + 1 }, false},
		{"zero means unset", func(s *Settings) { s.P2PMaxHeight = 0; s.P2PMaxFPS = 0 }, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := base
			c.edit(&s)
			if got := s.Valid(); got != c.ok {
				t.Fatalf("Valid() = %v, want %v", got, c.ok)
			}
		})
	}
}
