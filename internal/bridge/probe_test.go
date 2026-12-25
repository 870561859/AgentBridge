package bridge

import (
	"bytes"
	"testing"
)

func TestEngineProbe(t *testing.T) {
	var out bytes.Buffer
	p := probe{out: &out}
	if p.verify() == nil {
		t.Fatal("empty stub reported success")
	}
	for _, s := range []string{marker[:3], marker[3:] + "中文", " test"} {
		if n, e := p.Write([]byte(s)); e != nil || n != len(s) {
			t.Fatal(n, e)
		}
	}
	if p.verify() != nil || out.String() != "中文 test" {
		t.Fatal("bootstrap framing error")
	}
}
