//go:build mesh

package main

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"slices"
	"time"
	"unicode/utf8"

	c "github.com/doc66666/Rhyaxon/internal/contracts"
)

// v4 changes only the wire format of a page. The dictionary is local to the
// message, so a dropped reply, restarted peer or alternate path needs no reset.
// ID zero defines a new 12-byte map key. Positive IDs refer to earlier keys.
// The low three bits of each edge reference encode its route.
type topologyFrame struct {
	mapDelta
	Page []byte `json:"page"`
}

var mapRoutes = [...]string{"pending", "offline", "available", "direct", "relay"}

func packTopology(d mapDelta) (topologyFrame, error) {
	f := topologyFrame{mapDelta: d}
	f.Rows = nil
	dict := make(map[string]uint64, len(d.Rows))
	buf := binary.AppendUvarint(nil, uint64(len(d.Rows)))
	put := func(key string, route uint64) bool {
		ref := dict[key]
		buf = binary.AppendUvarint(buf, ref<<3|route)
		if ref != 0 {
			return true
		}
		if !validMapKey(key) {
			return false
		}
		dict[key] = uint64(len(dict) + 1)
		buf, _ = hex.AppendDecode(buf, []byte(key))
		return true
	}
	for _, row := range d.Rows {
		if !put(row.ID, 0) {
			return topologyFrame{}, c.ErrInvalid
		}
		buf = binary.AppendUvarint(buf, row.Rev)
		buf = binary.AppendUvarint(buf, uint64(row.Age))
		buf = binary.AppendUvarint(buf, uint64(row.Hops))
		buf = binary.AppendUvarint(buf, uint64(len(row.Name)))
		buf = append(buf, row.Name...)
		buf = binary.AppendUvarint(buf, uint64(len(row.Links)))
		for _, edge := range row.Links {
			code := slices.Index(mapRoutes[:], edge.Route)
			if code < 0 || !put(edge.To, uint64(code)) {
				return topologyFrame{}, c.ErrInvalid
			}
		}
	}
	f.Page = buf
	return f, nil
}

func (f topologyFrame) unpack() (mapDelta, error) {
	buf := f.Page
	if f.Rows != nil || len(buf) == 0 || len(buf) > 288<<10 {
		return mapDelta{}, c.ErrInvalid
	}
	// Check all lengths before allocation. A bad varint invalidates the whole
	// page, including its acknowledgement. Never merge a valid prefix alone.
	number := func() uint64 {
		v, n := binary.Uvarint(buf)
		if n <= 0 {
			buf = nil
			return ^uint64(0)
		}
		buf = buf[n:]
		return v
	}
	count := number()
	if count == 0 || count > rosterLimit {
		return mapDelta{}, c.ErrInvalid
	}
	dict := make([]string, 0, count)
	key := func(ref uint64) string {
		if ref == 0 {
			if len(buf) < 12 {
				return ""
			}
			id := hex.EncodeToString(buf[:12])
			buf = buf[12:]
			dict = append(dict, id)
			return id
		}
		if ref > uint64(len(dict)) {
			return ""
		}
		return dict[ref-1]
	}
	d := f.mapDelta
	d.Rows = make([]mapRow, count)
	left := uint64(rosterEdges)
	for i := range d.Rows {
		r := &d.Rows[i]
		ref := number()
		if ref&7 != 0 {
			return mapDelta{}, c.ErrInvalid
		}
		r.ID = key(ref >> 3)
		r.Rev = number()
		age, hops, length := number(), number(), number()
		if r.ID == "" || age >= uint64(rosterLife.Milliseconds()) || hops >= rosterLimit ||
			length > 160 || length > uint64(len(buf)) || !utf8.Valid(buf[:length]) {
			return mapDelta{}, c.ErrInvalid
		}
		r.Age, r.Hops = int64(age), int(hops)
		r.Name, buf = string(buf[:length]), buf[length:]
		n := number()
		if n > left || n > rosterLimit || n > uint64(len(buf)) {
			return mapDelta{}, c.ErrInvalid
		}
		left -= n
		if n > 0 {
			r.Links = make([]mapEdge, n)
		}
		for j := range r.Links {
			v := number()
			id := key(v >> 3)
			if id == "" || v&7 >= uint64(len(mapRoutes)) {
				return mapDelta{}, c.ErrInvalid
			}
			r.Links[j] = mapEdge{id, mapRoutes[v&7]}
		}
	}
	if len(buf) != 0 {
		return mapDelta{}, c.ErrInvalid
	}
	return d, nil
}

// Remember downgrade per pairing. A timeout says nothing about protocol
// support and must not trigger another (larger) transfer.
func (l *meshLink) transferMap(ctx context.Context, id, epoch string, query mapDelta) (mapDelta, error) {
	v := &l.view
	v.mu.Lock()
	cur := v.ledger.peers[id]
	compact := cur != nil && cur.epoch == epoch && !time.Now().Before(cur.plainUntil)
	tryHub := compact && !time.Now().Before(cur.v4Until)
	var remoteHas uint64
	if tryHub {
		remoteHas = cur.remoteHas
	}
	v.mu.Unlock()
	if tryHub {
		prev := v.knownRow(id, epoch)
		if len(query.Rows[0].Links) >= mapHub || len(prev.Links) >= mapHub {
			q, err := v.packHub(query, prev.Rev, remoteHas)
			if err != nil {
				return mapDelta{}, err
			}
			var response hubFrame
			err = l.control(ctx, id, "directory.topology.v5", q, &response)
			if err == nil {
				var answer mapDelta
				answer, err = v.unpackHub(id, epoch, response)
				if err == nil {
					return answer, nil
				}
			}
			// A restarted peer can lose the reference. Send one complete
			// page on the same connection budget, never on a timeout.
			if !errors.Is(err, c.ErrUnsupported) && !errors.Is(err, c.ErrConflict) {
				return mapDelta{}, err
			}
			v.mu.Lock()
			cur.remoteHas = 0
			if errors.Is(err, c.ErrUnsupported) {
				cur.v4Until = time.Now().Add(10 * time.Minute)
			}
			v.mu.Unlock()
		}
	}
	if compact {
		q, err := packTopology(query)
		if err != nil {
			return mapDelta{}, err
		}
		var result topologyFrame
		err = l.control(ctx, id, "directory.topology.v4", q, &result)
		if err == nil {
			return result.unpack()
		}
		if !errors.Is(err, c.ErrUnsupported) {
			return mapDelta{}, err
		}
		v.mu.Lock()
		cur.plainUntil = time.Now().Add(10 * time.Minute)
		v.mu.Unlock()
	}
	var d mapDelta
	err := l.control(ctx, id, "directory.topology.v3", query, &d)
	return d, err
}
