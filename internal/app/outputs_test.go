package app

import (
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"mygo-music/internal/lyrics"
)

// Only a local reader with the key can see the current and upcoming timed lines.
func TestPlaybackAPI(t *testing.T) {
	o := &outputs{}
	p := &playbackInfo{Title: "示例"}
	p.lines([]lyrics.Line{{At: time.Second, Text: "第一句", Translation: "one"}, {At: 3 * time.Second, Text: "第二句"}}, time.Second)
	o.latest.Store(p)
	for _, tc := range []struct {
		method, host, key string
		code              int
	}{
		{"GET", "192.168.1.3", "test", 200}, {"GET", "192.168.1.3", "bad", 403}, {"GET", "203.0.113.3", "test", 403}, {"POST", "192.168.1.3", "test", 405},
	} {
		r := httptest.NewRequest(tc.method, "/api/v1/now?key="+tc.key, nil)
		r.RemoteAddr = tc.host + ":1234"
		w := httptest.NewRecorder()
		o.handler("test").ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Errorf("%v: %d", tc, w.Code)
		}
		if w.Code == 200 {
			var result playbackInfo
			if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil || result.Lyric != "第一句" || result.Translation != "one" || result.Next != "第二句" || result.NextAt != 3000 {
				t.Fatalf("got %+v, %v", result, err)
			}
		}
	}
}

// Switching off the API removes its link and stops publishing.
func TestDeviceSettings(t *testing.T) {
	a := newTestApp()
	a.settingsPage.Set("devices")
	a.settings.OpenAPI = true
	a.outputs = &outputs{stop: make(chan struct{}), link: "test"}
	defer a.stopOutputs()
	tt := ui.NewTester(a.settingsView, 760, 900)
	tt.Frame()
	top, ok := tt.Find("Open API")
	if !ok {
		t.Fatal("missing API switch")
	}
	desc, ok := tt.Find("Allow devices on your private network to read playback and lyrics over HTTP. Keep the link private.")
	if !ok {
		t.Fatal("missing API description")
	}
	tt.ClickAt(ui.Point{X: 704, Y: (top.Y + desc.Y + desc.H) / 2})
	tt.Frame()
	tt.Frame()
	if a.settings.OpenAPI || a.outputs != nil {
		t.Fatal("API still running")
	}
	if _, ok := tt.Find("Copy API Link"); ok {
		t.Fatal("stale link")
	}
}

// A real client on the LAN interface can retrieve a snapshot and loses access on close.
func TestLiveDeviceAPI(t *testing.T) {
	if os.Getenv("MM_DEVICE_TEST") == "" {
		t.Skip()
	}
	o := &outputs{stop: make(chan struct{})}
	a := &app{outputs: o}
	defer a.stopOutputs()
	o.latest.Store(&playbackInfo{Title: "Example", Lyric: "测试"})
	o.listen(rand.Text())
	if o.server == nil {
		t.Fatal(o.status)
	}
	t.Log(o.status)
	client := http.Client{Transport: &http.Transport{}, Timeout: 2 * time.Second}
	resp, err := client.Get(o.link)
	if err != nil {
		t.Fatal("connection failed")
	}
	defer resp.Body.Close()
	var got playbackInfo
	if err = json.NewDecoder(resp.Body).Decode(&got); err != nil || got.Lyric != "测试" {
		t.Fatalf("status %d, %v", resp.StatusCode, err)
	}
	a.stopOutputs()
	if r, err := client.Get(o.link); err == nil {
		r.Body.Close()
		t.Fatal("listener still active")
	}
}
