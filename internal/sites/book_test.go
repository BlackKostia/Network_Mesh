package sites

import (
	"testing"
	"time"
)

func TestBook(t *testing.T) {
	b, at := Book{}, time.Date(2026, 12, 28, 19, 0, 0, 0, time.Local)
	for _, m := range []int{0, 1, 5, 14, 40} { // the third and fourth are one visit
		b.Add("aa", "youtube.com", at.Add(time.Duration(m)*time.Minute))
	}
	b.Add("aa", "googlevideo.com", at)
	b.Add("aa", "old.com", at.AddDate(0, 0, -7))
	b.Add("aa", "kept.com", at.AddDate(0, 0, -6))
	b.Add("bb", "gone.com", at)
	if !b.Expire(at, 7, []string{"aa"}) || b["bb"] != nil || len(b.Days("aa")) != 2 {
		t.Error(b.Days("aa"), b["bb"])
	}
	rows := b.Rows("aa", "2026-12-28")
	if len(rows) != 2 || rows[0].Site != "youtube.com" || rows[0].Times != 2 || rows[0].Service || !rows[1].Service {
		t.Errorf("%+v", rows)
	}
	if b.Expire(at, 7, []string{"aa"}) {
		t.Error("nothing was left to delete")
	}
	for i := range maxSites + 10 {
		b.Add("aa", string(rune('a'+i%26))+time.Duration(i).String()+".com", at)
	}
	if n := len(b["aa"]["2026-12-28"]); n != maxSites {
		t.Error(n)
	}
}
