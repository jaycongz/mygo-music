package app

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"mygo-music/internal/lyrics"
)

type playbackInfo struct {
	timed       *lyrics.Line
	Title       string `json:"title"`
	Artist      string `json:"artist"`
	Playing     bool   `json:"playing"`
	Position    int64  `json:"position_ms"`
	Duration    int64  `json:"duration_ms"`
	Lyric       string `json:"lyric"`
	Translation string `json:"translation"`
	Next        string `json:"next_lyric"`
	NextAt      int64  `json:"next_ms"`
}

func (p *playbackInfo) lines(lines []lyrics.Line, pos time.Duration) {
	i := lyrics.Index(lines, pos)
	if i >= 0 && (lines[i].End <= 0 || pos < lines[i].End) {
		p.timed = &lines[i]
		p.Lyric = lines[i].Text
		p.Translation = lines[i].Translation
	}
	if i+1 < len(lines) {
		p.Next = lines[i+1].Text
		p.NextAt = lines[i+1].At.Milliseconds()
	}
}

type outputs struct {
	stop         chan struct{}
	tick         *time.Ticker
	server       *http.Server
	status, link string
	latest       atomic.Pointer[playbackInfo]
	bar          taskbarDisplay
}
type taskbarDisplay interface {
	update(playbackInfo)
	close()
}

var newTaskbar func(*app) taskbarDisplay

func (a *app) apiStatus() string {
	if a.outputs == nil {
		return ""
	}
	return a.outputs.status
}
func (a *app) stopOutputs() {
	if o := a.outputs; o != nil {
		a.outputs = nil
		close(o.stop)
		if o.tick != nil {
			o.tick.Stop()
		}
		if o.server != nil {
			o.server.Close()
		}
		if o.bar != nil {
			o.bar.close()
		}
	}
}

func (a *app) configureOutputs() {
	a.stopOutputs()
	s := &a.settings
	if !s.OpenAPI && !s.TaskbarLyrics {
		return
	}
	o := &outputs{stop: make(chan struct{})}
	a.outputs = o
	if s.TaskbarLyrics && newTaskbar != nil {
		o.bar = newTaskbar(a)
	}
	a.publish(o)
	if s.OpenAPI {
		if s.APIKey == "" {
			s.APIKey = rand.Text()
			s.save()
		}
		o.listen(s.APIKey)
	}
	// Only the UI thread reads the player. Bound pending work when it is busy.
	o.tick = time.NewTicker(o.interval())
	go func() {
		var pending atomic.Bool
		for {
			select {
			case <-o.stop:
				return
			case <-o.tick.C:
				if pending.CompareAndSwap(false, true) {
					a.post(func() {
						pending.Store(false)
						if a.outputs == o {
							a.publish(o)
						}
					})
				}
			}
		}
	}()
}

func (a *app) publish(o *outputs) {
	p := a.pl
	info := &playbackInfo{NextAt: -1}
	var display playbackInfo
	if tr := p.Current(); tr != nil {
		pos := p.Position()
		info.Title, info.Artist = tr.Name, tr.ArtistNames()
		info.Playing = p.Playing()
		info.Position, info.Duration = pos.Milliseconds(), p.Duration().Milliseconds()
		lines, loaded := p.Lyrics()
		info.lines(lines, pos)
		if o.bar != nil {
			display = info.forTaskbar(lines, loaded, pos)
		}
	}
	o.latest.Store(info)
	if o.bar != nil {
		o.bar.update(display)
	}
}

// The device API observes each end time. The taskbar keeps a stable pair
// of lines through pauses, including a preview before the first syllable.
func (p playbackInfo) forTaskbar(lines []lyrics.Line, loaded bool, pos time.Duration) playbackInfo {
	if len(lines) == 0 {
		if !loaded {
			return playbackInfo{}
		}
		return p
	}
	i := max(0, lyrics.Index(lines, pos))
	for i > 0 && lines[i].Text == "" {
		i--
	}
	for i < len(lines) && lines[i].Text == "" {
		i++
	}
	if i == len(lines) {
		return p
	}
	p.timed = &lines[i]
	p.Lyric, p.Translation = lines[i].Text, lines[i].Translation
	p.Next = ""
	for j := i + 1; j < len(lines); j++ {
		if lines[j].Text != "" {
			p.Next = lines[j].Text
			break
		}
	}
	return p
}

func privateIP() net.IP {
	// Ask the routing table which interface is preferred, without sending data.
	if c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: net.IPv4(192, 0, 2, 1), Port: 9}); err == nil {
		defer c.Close()
		if ip := c.LocalAddr().(*net.UDPAddr).IP; ip.IsPrivate() {
			return ip
		}
	}
	addrs, _ := net.InterfaceAddrs()
	for _, addr := range addrs {
		if n, ok := addr.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsPrivate() {
			return n.IP
		}
	}
	return nil
}
func (o *outputs) listen(key string) {
	ip := privateIP()
	if ip == nil {
		o.status = T("No private IPv4 address")
		return
	}
	ln, err := net.Listen("tcp4", net.JoinHostPort(ip.String(), "17832"))
	if err != nil {
		o.status = err.Error()
		return
	}
	o.status = "http://" + ln.Addr().String() + "/api/v1/now"
	o.link = o.status + "?key=" + key
	o.server = &http.Server{Handler: o.handler(key), ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 4096}
	go o.server.Serve(ln)
}

func (o *outputs) handler(key string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		if !net.ParseIP(host).IsPrivate() || key == "" || subtle.ConstantTimeCompare([]byte(key), []byte(r.URL.Query().Get("key"))) != 1 {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.URL.Path != "/api/v1/now" {
			http.NotFound(w, r)
			return
		}
		if r.Method != "GET" {
			w.Header().Set("Allow", "GET")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(o.latest.Load())
	})
}

func (o *outputs) interval() time.Duration {
	if o.bar != nil {
		return 60 * time.Millisecond
	}
	return 200 * time.Millisecond
}

// Refresh just the lyric window so changing its layout keeps ESP32 connections alive.
func (a *app) changeTaskbar() {
	a.changed()
	o := a.outputs
	if o == nil || !a.settings.OpenAPI && !a.settings.TaskbarLyrics {
		a.configureOutputs()
		return
	}
	if o.bar != nil {
		o.bar.close()
		o.bar = nil
	}
	if a.settings.TaskbarLyrics && newTaskbar != nil {
		o.bar = newTaskbar(a)
		a.publish(o)
	}
	if o.tick != nil {
		o.tick.Reset(o.interval())
	}
}
