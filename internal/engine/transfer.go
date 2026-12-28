package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	bufSize  = 64 << 10
	minSplit = 1 << 20 // a segment is only split while at least this much is left
)

// transfer is one running attempt at an item. Item and segment fields are
// guarded by Manager.mu.
type transfer struct {
	m       *Manager
	it      *Item
	req     *request
	ctx     context.Context
	cancel  context.CancelFunc
	f       *os.File
	wg      sync.WaitGroup
	active  int
	allowed int // connection cap, lowered when the server refuses more
	err     error
	done    chan struct{}
	timeout time.Duration
	retries int
}

func (t *transfer) fail(err error) {
	t.m.mu.Lock()
	if t.err == nil {
		t.err = err
	}
	t.m.mu.Unlock()
	t.cancel()
}

// runFile downloads it.URL into the part file and returns nil when all bytes are on disk.
func (t *transfer) runFile() error {
	m, it := t.m, t.it
	m.mu.Lock()
	resume := it.Resumable == "yes" && len(it.Segments) > 0 && exists(it.partPath())
	if !resume {
		it.Segments, it.Done = nil, 0
	} else {
		t.req.validator = validatorOf(it)
	}
	dir, part := it.Dir, it.partPath()
	m.mu.Unlock()

	if err := os.MkdirAll(dir, 0o755); err != nil {
		return &fatalError{"The folder cannot be created: " + err.Error()}
	}
	flags := os.O_RDWR | os.O_CREATE
	if !resume {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return &fatalError{"The file cannot be written: " + err.Error()}
	}
	m.mu.Lock()
	t.f = f
	m.mu.Unlock()
	defer func() { f.Close() }()
	if m.Hooks.PreparePart != nil {
		m.Hooks.PreparePart(f)
	}

	if !resume {
		body, bodyCancel, err := t.first()
		if err != nil {
			return err
		}
		m.mu.Lock()
		seg := it.Segments[0]
		seg.owned = true
		t.active = 1
		m.mu.Unlock()
		t.wg.Add(1)
		go t.worker(seg, body, bodyCancel)
	}
	m.mu.Lock()
	parallel := it.Resumable == "yes"
	n := t.allowed - t.active
	m.mu.Unlock()
	if parallel {
		for i := 0; i < n; i++ {
			t.spawn()
		}
	}
	t.wg.Wait()

	m.mu.Lock()
	defer m.mu.Unlock()
	if t.err != nil {
		return t.err
	}
	if t.ctx.Err() != nil {
		return t.ctx.Err()
	}
	for _, s := range it.Segments {
		if !s.complete() {
			return errors.New("the download stopped before it was complete")
		}
	}
	if err := f.Sync(); err != nil {
		return &fatalError{"The file could not be saved: " + err.Error()}
	}
	return nil
}

func validatorOf(it *Item) string {
	if it.ETag != "" && !strings.HasPrefix(it.ETag, "W/") {
		return it.ETag
	}
	return it.LastModified
}

// first opens the initial connection and learns size, name and range support.
func (t *transfer) first() (io.ReadCloser, context.CancelFunc, error) {
	m, it := t.m, t.it
	for try := 0; ; try++ {
		ctx, cancel := context.WithCancel(t.ctx)
		body, r, err := t.req.open(ctx, 0)
		if err != nil {
			cancel()
			if t.ctx.Err() != nil {
				return nil, nil, t.ctx.Err()
			}
			if isFatal(err) || try >= t.retries {
				return nil, nil, err
			}
			if err := sleep(t.ctx, backoff(try, err)); err != nil {
				return nil, nil, err
			}
			continue
		}
		m.mu.Lock()
		if msg := m.apply(it, r); msg != "" {
			m.mu.Unlock()
			body.Close()
			cancel()
			return nil, nil, &fatalError{msg}
		}
		if m.Hooks.FreeSpace != nil && r.size > 0 {
			if free, ok := m.Hooks.FreeSpace(it.Dir); ok && free < r.size {
				m.mu.Unlock()
				body.Close()
				cancel()
				return nil, nil, &fatalError{"There is not enough free space on the drive for this file."}
			}
		}
		end := r.size
		it.Segments = []*Segment{{Start: 0, End: end}}
		t.req.validator = validatorOf(it)
		m.dirty = true
		m.mu.Unlock()
		return body, cancel, nil
	}
}

// spawn starts one more worker if there is work left and the cap allows it.
func (t *transfer) spawn() bool {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	if t.ctx.Err() != nil || t.active >= t.allowed {
		return false
	}
	seg := t.nextSegment()
	if seg == nil {
		return false
	}
	t.active++
	t.wg.Add(1)
	go t.worker(seg, nil, nil)
	return true
}

// nextSegment claims an idle unfinished segment, or splits the largest
// running one in half. Caller holds m.mu.
func (t *transfer) nextSegment() *Segment {
	it := t.it
	for _, s := range it.Segments {
		if !s.owned && !s.complete() {
			s.owned = true
			return s
		}
	}
	if it.Resumable != "yes" {
		return nil
	}
	var big *Segment
	var left int64
	idx := 0
	for i, s := range it.Segments {
		if l := s.End - s.pos(); s.owned && l > left {
			big, left, idx = s, l, i
		}
	}
	if big == nil || left < 2*minSplit {
		return nil
	}
	mid := big.pos() + left/2
	ns := &Segment{Start: mid, End: big.End, owned: true}
	big.End = mid
	it.Segments = append(it.Segments, nil)
	copy(it.Segments[idx+2:], it.Segments[idx+1:])
	it.Segments[idx+1] = ns
	return ns
}

func (t *transfer) worker(seg *Segment, body io.ReadCloser, cancel context.CancelFunc) {
	m := t.m
	defer t.wg.Done()
	// Leaving must be recorded under the same lock as the decision to leave,
	// otherwise a segment handed back by one worker could be missed by all.
	left := false
	leave := func() { // caller holds m.mu
		if !left {
			left = true
			t.active--
			if seg != nil {
				seg.owned, seg.state = false, ""
			}
		}
	}
	defer func() {
		m.mu.Lock()
		leave()
		m.mu.Unlock()
	}()
	fails := 0
	for seg != nil {
		before := t.progress(seg)
		err := t.fetch(seg, body, cancel)
		body, cancel = nil, nil
		if t.ctx.Err() != nil {
			return
		}
		m.mu.Lock()
		if err == nil && seg.complete() {
			seg.owned, seg.state = false, "Finished"
			if seg = t.nextSegment(); seg == nil {
				leave()
			}
			fails = 0
			m.mu.Unlock()
			continue
		}
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		if seg.pos() > before {
			fails = 0
		}
		single := t.it.Resumable != "yes"
		// A server that dislikes many connections refuses the extra ones.
		// Give the segment back and carry on with fewer.
		if t.active > 1 && refused(err) {
			t.allowed = max(1, t.active-1)
			leave()
			m.mu.Unlock()
			return
		}
		seg.state = "Reconnecting"
		m.mu.Unlock()
		if isFatal(err) || fails >= t.retries {
			t.fail(err)
			return
		}
		if single && before+t.progress(seg) > 0 {
			// Cannot resume: start the single stream again from zero.
			m.mu.Lock()
			seg.Done, t.it.Done = 0, 0
			m.mu.Unlock()
			if err := t.f.Truncate(0); err != nil {
				t.fail(&fatalError{err.Error()})
				return
			}
			fails++ // progress does not count when it is thrown away
		} else {
			fails++
		}
		if sleep(t.ctx, backoff(fails-1, err)) != nil {
			return
		}
	}
}

func (t *transfer) progress(s *Segment) int64 {
	t.m.mu.Lock()
	defer t.m.mu.Unlock()
	return s.pos()
}

func refused(err error) bool {
	var he *httpError
	if errors.As(err, &he) {
		return he.code == 403 || he.code == 429 || he.code == 503 || he.code == 509
	}
	return false
}

func isFatal(err error) bool {
	var fe *fatalError
	if errors.As(err, &fe) {
		return true
	}
	var he *httpError
	return errors.As(err, &he) && he.fatal()
}

func backoff(n int, err error) time.Duration {
	var he *httpError
	if errors.As(err, &he) && he.after > 0 {
		return he.after
	}
	d := time.Second << min(n, 5)
	return min(d, 30*time.Second)
}

// fetch reads one segment until its (possibly shrinking) end.
func (t *transfer) fetch(seg *Segment, body io.ReadCloser, cancel context.CancelFunc) error {
	m, it := t.m, t.it
	ctx := t.ctx
	if body == nil {
		ctx, cancel = context.WithCancel(t.ctx)
		m.mu.Lock()
		off := seg.pos()
		seg.state = "Connecting"
		size := it.Size
		m.mu.Unlock()
		var r *remote
		var err error
		if body, r, err = t.req.open(ctx, off); err != nil {
			cancel()
			return err
		}
		if size >= 0 && r.size >= 0 && r.size != size {
			body.Close()
			cancel()
			return errChanged
		}
	}
	defer cancel()
	defer body.Close()
	m.mu.Lock()
	seg.state = "Receiving data"
	m.mu.Unlock()

	var stalled atomic.Bool
	watch := time.AfterFunc(t.timeout, func() { stalled.Store(true); cancel(); body.Close() })
	defer watch.Stop()
	buf := make([]byte, bufSize)
	for {
		n := it.limit.chunk(m.global.chunk(bufSize))
		watch.Reset(t.timeout)
		n, rerr := body.Read(buf[:n])
		watch.Stop()
		if n > 0 {
			m.mu.Lock()
			off := seg.pos()
			if seg.End >= 0 && int64(n) > seg.End-off {
				n = int(seg.End - off)
			}
			m.mu.Unlock()
			if _, err := t.f.WriteAt(buf[:n], off); err != nil {
				return &fatalError{"The disk refused the data: " + err.Error()}
			}
			m.mu.Lock()
			seg.Done += int64(n)
			it.Done += int64(n)
			fin := seg.complete()
			m.dirty = true
			m.mu.Unlock()
			if fin {
				return nil
			}
			if err := m.global.Wait(t.ctx, n); err != nil {
				return err
			}
			if err := it.limit.Wait(t.ctx, n); err != nil {
				return err
			}
		}
		if rerr == io.EOF {
			m.mu.Lock()
			if seg.End < 0 { // size was unknown: the end of the stream is the end of the file
				seg.End = seg.pos()
				it.Size = seg.End
			}
			m.mu.Unlock()
			return nil
		}
		if rerr != nil {
			if stalled.Load() {
				return fmt.Errorf("the server stopped sending data")
			}
			return rerr
		}
	}
}
