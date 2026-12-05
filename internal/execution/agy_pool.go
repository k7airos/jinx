package execution

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	defaultAgyMaxTurns   = 20
	defaultAgyIdleTTL    = 15 * time.Minute
	defaultAgyMaxWorkers = 8

	agyGracefulCloseWait = 300 * time.Millisecond
	agyKillReapWait      = 2 * time.Second
)

type agyWorkerKey struct {
	backendID  string
	groupID    string
	configHash string
}

type agySlot struct {
	sem     chan struct{}
	waiters int
}

type agyStdoutLine struct {
	data []byte
	err  error
}

type agyStderrBuf struct {
	mu    sync.Mutex
	buf   []byte
	limit int
}

func (b *agyStderrBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	if n >= b.limit {
		b.buf = append(b.buf[:0], p[n-b.limit:]...)
		return n, nil
	}
	if len(b.buf)+n > b.limit {
		drop := len(b.buf) + n - b.limit
		copy(b.buf, b.buf[drop:])
		b.buf = b.buf[:len(b.buf)-drop]
	}
	b.buf = append(b.buf, p...)
	return n, nil
}

func (b *agyStderrBuf) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return string(b.buf)
}

func (b *agyStderrBuf) Reset() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = b.buf[:0]
}

type agyWorker struct {
	key            agyWorkerKey
	cmd            *exec.Cmd
	pid            int
	stdin          io.WriteCloser
	lines          chan agyStdoutLine
	stderr         *agyStderrBuf
	abortRead      chan struct{}
	exited         chan struct{}
	exitErr        error
	conversationID string
	turns          int
	maxTurns       int
	idleTTL        time.Duration
	lastUsed       time.Time
	busy           bool

	closeOnce sync.Once
	killOnce  sync.Once
}

func (w *agyWorker) isDead() bool {
	select {
	case <-w.exited:
		return true
	default:
		return false
	}
}

func (w *agyWorker) kill() {
	w.killOnce.Do(func() {
		close(w.abortRead)
		w.closeOnce.Do(func() {
			if w.stdin != nil {
				_ = w.stdin.Close()
			}
		})
		if w.pid > 0 && !w.isDead() {
			_ = syscall.Kill(-w.pid, syscall.SIGKILL)
		}
		select {
		case <-w.exited:
		case <-time.After(agyKillReapWait):
		}
	})
}

func (w *agyWorker) closeGraceful() {
	w.closeOnce.Do(func() {
		if w.stdin != nil {
			_ = w.stdin.Close()
		}
	})
	if w.isDead() {
		return
	}
	select {
	case <-w.exited:
		return
	case <-time.After(agyGracefulCloseWait):
	}
	w.kill()
}

type agyPool struct {
	mu          sync.Mutex
	closed      bool
	workers     map[agyWorkerKey]*agyWorker
	slots       map[agyWorkerKey]*agySlot
	stopCh      chan struct{}
	janitorTick time.Duration
	janitorOn   bool
	janitorDone chan struct{}
	now         func() time.Time
}

func newAgyPool() *agyPool {
	return &agyPool{
		workers: map[agyWorkerKey]*agyWorker{},
		slots:   map[agyWorkerKey]*agySlot{},
		stopCh:  make(chan struct{}),
		now:     time.Now,
	}
}

func resolveAgyPoolPolicy(options AgyOptions) (maxTurns int, idleTTL time.Duration, maxWorkers int) {
	maxTurns = options.MaxTurns
	if maxTurns <= 0 {
		maxTurns = defaultAgyMaxTurns
	}
	if options.IdleTTLSec > 0 {
		idleTTL = time.Duration(options.IdleTTLSec) * time.Second
	} else {
		idleTTL = defaultAgyIdleTTL
	}
	maxWorkers = options.MaxWorkers
	if maxWorkers <= 0 {
		maxWorkers = defaultAgyMaxWorkers
	}
	return maxTurns, idleTTL, maxWorkers
}

func agyConfigHash(options AgyOptions, model string, timeoutSec int) string {
	h := sha256.New()
	write := func(parts ...string) {
		for _, part := range parts {
			_, _ = h.Write([]byte(part))
			_, _ = h.Write([]byte{0})
		}
	}
	write(options.Command, options.Dir)
	for _, env := range options.Env {
		write("env", env)
	}
	for _, arg := range buildAgyArgs(options, model, timeoutSec) {
		write("arg", arg)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (p *agyPool) ensureJanitorLocked(idleTTL time.Duration) {
	if p.closed {
		return
	}
	tick := idleTTL / 2
	if tick < 25*time.Millisecond {
		tick = 25 * time.Millisecond
	}
	if tick > 30*time.Second {
		tick = 30 * time.Second
	}
	if p.janitorOn {
		return
	}
	p.janitorOn = true
	p.janitorTick = tick
	p.janitorDone = make(chan struct{})
	go p.runJanitor(tick, p.janitorDone)
}

func (p *agyPool) runJanitor(interval time.Duration, done chan struct{}) {
	defer close(done)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
			p.evictExpired()
		}
	}
}

func (p *agyPool) evictExpired() {
	var expired []*agyWorker
	p.mu.Lock()
	now := p.now()
	for key, w := range p.workers {
		if w.busy {
			continue
		}
		if w.isDead() || now.Sub(w.lastUsed) >= w.idleTTL {
			delete(p.workers, key)
			expired = append(expired, w)
		}
	}
	p.mu.Unlock()
	for _, w := range expired {
		w.closeGraceful()
	}
}

func (p *agyPool) Close() {
	p.mu.Lock()
	if p.closed {
		done := p.janitorDone
		p.mu.Unlock()
		if done != nil {
			<-done
		}
		return
	}
	p.closed = true
	close(p.stopCh)
	workers := make([]*agyWorker, 0, len(p.workers))
	for key, w := range p.workers {
		workers = append(workers, w)
		delete(p.workers, key)
	}
	done := p.janitorDone
	p.mu.Unlock()

	for _, w := range workers {
		w.closeGraceful()
	}
	if done != nil {
		<-done
	}
}

// snapshotWorkers returns active worker PIDs keyed by groupID (for tests/diagnostics).
func (p *agyPool) snapshotWorkers() map[agyWorkerKey]int {
	p.mu.Lock()
	defer p.mu.Unlock()
	out := make(map[agyWorkerKey]int, len(p.workers))
	for k, w := range p.workers {
		out[k] = w.pid
	}
	return out
}

func (p *agyPool) acquireSlot(ctx context.Context, key agyWorkerKey) (*agySlot, error) {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil, failure("unavailable", "agy_pool_closed")
	}
	slot := p.slots[key]
	if slot == nil {
		slot = &agySlot{sem: make(chan struct{}, 1)}
		slot.sem <- struct{}{}
		p.slots[key] = slot
	}
	slot.waiters++
	stopCh := p.stopCh
	p.mu.Unlock()

	select {
	case <-slot.sem:
		return slot, nil
	case <-ctx.Done():
		p.decrementSlotWaiter(key, slot)
		return nil, ctx.Err()
	case <-stopCh:
		p.decrementSlotWaiter(key, slot)
		return nil, failure("unavailable", "agy_pool_closed")
	}
}

func (p *agyPool) decrementSlotWaiter(key agyWorkerKey, slot *agySlot) {
	p.mu.Lock()
	slot.waiters--
	if slot.waiters == 0 && p.slots[key] == slot {
		delete(p.slots, key)
	}
	p.mu.Unlock()
}

func (p *agyPool) releaseSlot(key agyWorkerKey, slot *agySlot) {
	p.mu.Lock()
	slot.waiters--
	if slot.waiters == 0 && p.slots[key] == slot {
		delete(p.slots, key)
	}
	p.mu.Unlock()
	slot.sem <- struct{}{}
}

func (p *agyPool) execute(ctx context.Context, backendID string, options AgyOptions, model string, timeoutSec int, request Request, boundary func(func() error) error) (executionOutput, error) {
	stdinLine, err := marshalAgyEnvelope(request)
	if err != nil {
		return executionOutput{remote: "not_applicable"}, err
	}
	maxTurns, idleTTL, maxWorkers := resolveAgyPoolPolicy(options)
	key := agyWorkerKey{
		backendID:  backendID,
		groupID:    request.GroupID,
		configHash: agyConfigHash(options, model, timeoutSec),
	}

	slot, err := p.acquireSlot(ctx, key)
	if err != nil {
		return executionOutput{remote: "not_applicable"}, err
	}
	defer p.releaseSlot(key, slot)

	// Checkout existing healthy worker or make room for a new one.
	var worker *agyWorker
	var toClose []*agyWorker
	saturated := false

	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return executionOutput{remote: "not_applicable"}, failure("unavailable", "agy_pool_closed")
	}
	now := p.now()
	if existing := p.workers[key]; existing != nil {
		if existing.isDead() || now.Sub(existing.lastUsed) >= existing.idleTTL || existing.turns >= existing.maxTurns {
			delete(p.workers, key)
			toClose = append(toClose, existing)
		} else {
			existing.busy = true
			worker = existing
		}
	}
	if worker == nil {
		// Evict any expired idle workers first.
		for k, candidate := range p.workers {
			if !candidate.busy && (candidate.isDead() || now.Sub(candidate.lastUsed) >= candidate.idleTTL) {
				delete(p.workers, k)
				toClose = append(toClose, candidate)
			}
		}
		// Enforce bounded maxWorkers via LRU eviction of idle workers.
		for len(p.workers) >= maxWorkers {
			var oldestKey agyWorkerKey
			var oldest *agyWorker
			for k, candidate := range p.workers {
				if candidate.busy {
					continue
				}
				if oldest == nil || candidate.lastUsed.Before(oldest.lastUsed) {
					oldest = candidate
					oldestKey = k
				}
			}
			if oldest == nil {
				saturated = true
				break
			}
			delete(p.workers, oldestKey)
			toClose = append(toClose, oldest)
		}
		if !saturated {
			p.ensureJanitorLocked(idleTTL)
		}
	}
	p.mu.Unlock()

	for _, old := range toClose {
		old.closeGraceful()
	}

	// If every warm worker slot is currently busy with other groups, fall back cleanly to one-shot.
	if saturated {
		return runAgyOneShot(ctx, options, model, timeoutSec, request, boundary)
	}

	output := executionOutput{remote: "not_applicable"}
	isNew := worker == nil

	if !isNew && worker.isDead() {
		p.detachWorker(key, worker)
		worker.closeGraceful()
		worker = nil
		isNew = true
	}

	if isNew {
		args := buildAgyArgs(options, model, timeoutSec)
		spawned, startErr := p.startWorkerAtBoundary(key, options, args, maxTurns, idleTTL, stdinLine, boundary, &output)
		if startErr != nil {
			return output, startErr
		}
		worker = spawned
		p.mu.Lock()
		if !p.closed {
			p.workers[key] = worker
		}
		p.mu.Unlock()
	} else {
		worker.stderr.Reset()
		writeErr := boundary(func() error {
			output.remote = "unknown"
			if _, err := worker.stdin.Write(stdinLine); err != nil {
				return failure("backend_failed", "agy_write")
			}
			return nil
		})
		if writeErr != nil {
			if output.remote == "unknown" {
				p.detachWorker(key, worker)
				worker.kill()
			} else {
				p.markIdle(key, worker)
			}
			return output, writeErr
		}
	}

	parsed, turnErr := worker.awaitTurnResult(ctx)
	if turnErr != nil {
		p.detachWorker(key, worker)
		worker.kill()
		if parsed.external != "" {
			output.external = parsed.external
		}
		return output, turnErr
	}

	parsed.remote = output.remote
	worker.conversationID = parsed.external
	worker.turns++

	shouldRetire := worker.turns >= worker.maxTurns || worker.isDead()
	p.mu.Lock()
	worker.lastUsed = p.now()
	if p.closed || shouldRetire {
		if p.workers[key] == worker {
			delete(p.workers, key)
		}
		shouldRetire = true
	} else {
		worker.busy = false
	}
	p.mu.Unlock()

	if shouldRetire {
		worker.closeGraceful()
	}
	return parsed, nil
}

func (p *agyPool) startWorkerAtBoundary(
	key agyWorkerKey,
	options AgyOptions,
	args []string,
	maxTurns int,
	idleTTL time.Duration,
	stdinLine []byte,
	boundary func(func() error) error,
	output *executionOutput,
) (*agyWorker, error) {
	cmd := exec.Command(options.Command, args...)
	cmd.Dir = options.Dir
	cmd.Env = append(os.Environ(), options.Env...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	stdinPipe, err := cmd.StdinPipe()
	if err != nil {
		return nil, failure("backend_failed", "agy_pipe")
	}
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdinPipe.Close()
		return nil, failure("backend_failed", "agy_pipe")
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = stdinPipe.Close()
		_ = stdoutPipe.Close()
		return nil, failure("backend_failed", "agy_pipe")
	}

	var worker *agyWorker
	err = boundary(func() error {
		if err := cmd.Start(); err != nil {
			return failure("backend_failed", "agy_start")
		}
		output.remote = "unknown"
		worker = &agyWorker{
			key:       key,
			cmd:       cmd,
			pid:       cmd.Process.Pid,
			stdin:     stdinPipe,
			lines:     make(chan agyStdoutLine, 64),
			stderr:    &agyStderrBuf{limit: maxAgyStderrBytes},
			abortRead: make(chan struct{}),
			exited:    make(chan struct{}),
			maxTurns:  maxTurns,
			idleTTL:   idleTTL,
			lastUsed:  p.now(),
			busy:      true,
		}
		var pipesWG sync.WaitGroup
		pipesWG.Add(2)
		go func() {
			defer pipesWG.Done()
			worker.readStdout(stdoutPipe)
		}()
		go func() {
			defer pipesWG.Done()
			worker.drainStderr(stderrPipe)
		}()
		go func() {
			pipesWG.Wait()
			worker.waitProcess()
		}()

		if _, err := worker.stdin.Write(stdinLine); err != nil {
			return failure("backend_failed", "agy_write")
		}
		return nil
	})
	if err != nil {
		if worker != nil {
			worker.kill()
		}
		return nil, err
	}
	return worker, nil
}

func (w *agyWorker) readStdout(r io.Reader) {
	defer close(w.lines)
	reader := bufio.NewReaderSize(r, 8192)
	for {
		line, err := readLimitedLine(reader, maxAgyLineBytes)
		if len(line) > 0 {
			select {
			case w.lines <- agyStdoutLine{data: line}:
			case <-w.abortRead:
				return
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				select {
				case w.lines <- agyStdoutLine{err: err}:
				case <-w.abortRead:
				}
			}
			return
		}
	}
}

func (w *agyWorker) drainStderr(r io.Reader) {
	_, _ = io.Copy(w.stderr, r)
}

func (w *agyWorker) waitProcess() {
	w.exitErr = w.cmd.Wait()
	close(w.exited)
}

func (w *agyWorker) awaitTurnResult(ctx context.Context) (executionOutput, error) {
	parser := newAgyTurnParser(w.conversationID)
	for {
		select {
		case <-ctx.Done():
			w.kill()
			return executionOutput{}, ctx.Err()
		case item, ok := <-w.lines:
			if !ok {
				// Stdout closed before result; wait briefly for process exit to capture exit status and stderr.
				select {
				case <-w.exited:
				case <-ctx.Done():
					w.kill()
					return executionOutput{}, ctx.Err()
				case <-time.After(agyKillReapWait):
					w.kill()
				}
				if ctx.Err() != nil {
					return executionOutput{}, ctx.Err()
				}
				stderrText := w.stderr.String()
				if w.exitErr != nil {
					return executionOutput{}, classifyAgyError("", "", "", stderrText, false)
				}
				return executionOutput{}, failure("invalid_output", "agy_result_count")
			}
			if item.err != nil {
				if ctx.Err() != nil {
					w.kill()
					return executionOutput{}, ctx.Err()
				}
				return executionOutput{}, item.err
			}
			done, parsed, err := parser.feed(item.data, w.stderr.String())
			if done {
				if err != nil {
					if Code(err) == "invalid_output" {
						// Give stderr a tiny chance if process is exiting with error text.
						select {
						case <-w.exited:
						case <-time.After(20 * time.Millisecond):
						}
						if stderrText := strings.TrimSpace(w.stderr.String()); stderrText != "" {
							if reclassified := classifyAgyError("", "", "", stderrText, true); Code(reclassified) != "invalid_output" {
								return parsed, reclassified
							}
						}
					}
					return parsed, err
				}
				return parsed, nil
			}
		}
	}
}

func (p *agyPool) detachWorker(key agyWorkerKey, w *agyWorker) {
	p.mu.Lock()
	if p.workers[key] == w {
		delete(p.workers, key)
	}
	p.mu.Unlock()
}

func (p *agyPool) markIdle(key agyWorkerKey, w *agyWorker) {
	p.mu.Lock()
	if p.workers[key] == w {
		w.busy = false
	}
	p.mu.Unlock()
}
