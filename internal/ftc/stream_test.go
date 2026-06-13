package ftc

import "testing"

func TestParseMessage(t *testing.T) {
	cases := []struct {
		raw     string
		wantOK  bool
		wantTyp string
		wantNum int
	}{
		{`{"updateTime":1781305309922,"updateType":"MATCH_START","payload":{"number":1,"shortName":"P1","field":1}}`, true, "MATCH_START", 1},
		{`{"updateTime":1781305492222,"updateType":"MATCH_LOAD","payload":{"number":2,"shortName":"P2","field":1}}`, true, "MATCH_LOAD", 2},
		{"pong", false, "", 0},
		{"ping", false, "", 0},
		{"  pong  ", false, "", 0},
		{"", false, "", 0},
		{"not json", false, "", 0},
		{`{"updateTime":1,"payload":{}}`, false, "", 0}, // no updateType
	}
	for _, c := range cases {
		ev, ok := parseMessage([]byte(c.raw))
		if ok != c.wantOK {
			t.Errorf("parseMessage(%q) ok=%v, want %v", c.raw, ok, c.wantOK)
			continue
		}
		if ok {
			if ev.UpdateType != c.wantTyp {
				t.Errorf("parseMessage(%q) type=%q, want %q", c.raw, ev.UpdateType, c.wantTyp)
			}
			if ev.Payload.Number != c.wantNum {
				t.Errorf("parseMessage(%q) number=%d, want %d", c.raw, ev.Payload.Number, c.wantNum)
			}
		}
	}
}
