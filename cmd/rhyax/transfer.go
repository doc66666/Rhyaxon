package main

import (
	"slices"
	"sync"
	"time"
)

// Private, bounded, process-local view. No file paths, grants or message IDs
// leave the runtime. Each retry starts its own speed sample.
type transferView struct {
	Name      string `json:"name"`
	Peer      string `json:"peer"`
	Direction string `json:"direction"`
	Status    string `json:"status"`
	At        int64  `json:"at"`
	Bytes     int64  `json:"bytes"`
	Total     int64  `json:"total"`
	Rate      int64  `json:"rate"`
}
type transferBook struct {
	sync.Mutex
	rows []*transferProgress
}
type transferProgress struct {
	book    *transferBook
	key     string
	view    transferView
	start   time.Time
	updated time.Time
	initial int64
}

// An incoming attachment can span many separately authenticated calls.
func (b *transferBook) incoming(key, peer, name string, total int64) *transferProgress {
	b.Lock()
	for _, p := range b.rows {
		if p.key == key && p.view.Status == "传输中" && p.view.Total == total && p.view.Name == name {
			b.Unlock()
			return p
		}
	}
	b.Unlock()
	return b.start(key, peer, name, "接收", total)
}
func (b *transferBook) start(key, peer, name, direction string, total int64) *transferProgress {
	b.Lock()
	defer b.Unlock()
	p := &transferProgress{book: b, key: key, updated: time.Now(), view: transferView{Name: name, Peer: peer, At: time.Now().UnixMilli(), Direction: direction, Total: total, Status: "传输中"}}
	b.rows = slices.DeleteFunc(b.rows, func(old *transferProgress) bool { return old.key == key })
	b.rows = append([]*transferProgress{p}, b.rows[:min(99, len(b.rows))]...)
	return p
}
func (p *transferProgress) advance(n int64) {
	p.book.Lock()
	defer p.book.Unlock()
	if p.view.Status == "共享已撤销" {
		return
	}
	if p.start.IsZero() {
		p.start = time.Now()
		p.initial = n
	}
	p.updated = time.Now()
	p.view.Bytes = n
	if elapsed := time.Since(p.start); elapsed >= time.Second/4 {
		p.view.Rate = int64(float64(n-p.initial) / elapsed.Seconds())
	}
}
func (p *transferProgress) finish(err error) {
	p.book.Lock()
	defer p.book.Unlock()
	if p.view.Status == "共享已撤销" {
		return
	}
	p.view.Rate = 0
	if err != nil {
		p.view.Status = "未完成"
		return
	}
	p.view.Bytes = p.view.Total
	p.view.Status = "已完成"
}
func (b *transferBook) retire(peer string) {
	b.Lock()
	defer b.Unlock()
	for _, p := range b.rows {
		if p.view.Peer == peer && p.view.Status == "传输中" {
			p.view.Status = "共享已撤销"
			p.view.Rate = 0
		}
	}
}
func (b *transferBook) list() []transferView {
	b.Lock()
	defer b.Unlock()
	var out []transferView
	for _, p := range b.rows {
		v := p.view
		if v.Status == "传输中" && time.Since(p.updated) > 15*time.Second {
			v.Status = "等待继续"
			v.Rate = 0
		}
		out = append(out, v)
	}
	return out
}
