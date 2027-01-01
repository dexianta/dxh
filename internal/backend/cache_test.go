package backend

import (
	"encoding/json"
	"strconv"
	"testing"
)

func TestReadCacheBoundsSharedAnswers(t *testing.T) {
	rc := newReadCache()
	for i := range maxLastAnswers + 1 {
		rc.put(strconv.Itoa(i), "", nil, 0)
	}
	if len(rc.last) > maxLastAnswers || len(rc.entries) != len(rc.last) {
		t.Fatalf("live %d offline %d", len(rc.entries), len(rc.last))
	}
	rc = newReadCache()
	large := []json.RawMessage{make([]byte, 2<<20)}
	for i := range 32 {
		rc.put(strconv.Itoa(i), "", large, 0)
	}
	if rc.answerBytes > maxAnswerBytes || len(rc.entries) >= 16 {
		t.Fatalf("retained %d bytes in %d entries", rc.answerBytes, len(rc.entries))
	}
	for k := range rc.entries {
		if _, ok := rc.last[k]; !ok {
			t.Fatalf("evicted answer %q still live", k)
		}
	}
	before := rc.answerBytes
	rc.put("31", "", nil, 0)
	if rc.answerBytes != before-cap(large[0]) {
		t.Fatal("replacement did not release bytes")
	}
	rc.clear()
	rc.goOffline()
	if _, ok := rc.get("31"); !ok {
		t.Fatal("lost offline answer")
	}
}
