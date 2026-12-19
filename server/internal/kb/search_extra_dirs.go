package kb

import (
	"io"
	"os"
	"time"
)

var extraDirProbeBudget = 2 * time.Second
var probeExtraDir = readExtraDirEntry

func readExtraDirEntry(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.ReadDir(1)
	if err == io.EOF {
		return nil
	}
	return err
}

type extraDirProbe struct {
	done     chan struct{}
	deadline time.Time
	answered bool
	readable bool
	logged   bool
}

// extraDirAnswers bounds the wait for a directory read. A system call can stay blocked after the wait ends,
// so searches share that read's original deadline until it returns.
func (e *Engine) extraDirAnswers(dir string) (readable, unanswered bool) {
	budget := extraDirProbeBudget
	e.extraDirProbeMu.Lock()
	p := e.extraDirProbes[dir]
	if p == nil {
		p = &extraDirProbe{done: make(chan struct{}), deadline: time.Now().Add(budget)}
		if e.extraDirProbes == nil {
			e.extraDirProbes = make(map[string]*extraDirProbe)
		}
		e.extraDirProbes[dir] = p
		go e.runExtraDirProbe(dir, p, probeExtraDir)
	}
	deadline, done := p.deadline, p.done
	e.extraDirProbeMu.Unlock()

	if remaining := time.Until(deadline); remaining > 0 {
		timer := time.NewTimer(remaining)
		defer timer.Stop()
		select {
		case <-done:
		case <-timer.C:
		}
	}

	e.extraDirProbeMu.Lock()
	// Check the recorded answer even if the timer fired, since both may be ready when the waiter resumes.
	if p.answered {
		readable = p.readable
		e.extraDirProbeMu.Unlock()
		return readable, false
	}
	logTimeout := !p.logged
	p.logged = true
	e.extraDirProbeMu.Unlock()
	if logTimeout {
		e.logf("extra folder did not answer within %s: skipped by searches until it does", budget)
	}
	return false, true
}

func (e *Engine) runExtraDirProbe(dir string, p *extraDirProbe, probe func(string) error) {
	err := probe(dir)
	e.extraDirProbeMu.Lock()
	p.answered = time.Now().Before(p.deadline)
	p.readable = err == nil
	delete(e.extraDirProbes, dir)
	close(p.done)
	e.extraDirProbeMu.Unlock()
}
