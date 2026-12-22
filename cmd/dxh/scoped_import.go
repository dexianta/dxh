package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"syscall"
	"time"

	"github.com/dexianta/dxh/internal/store"
)

// Before 0.3.0 each `dxh .` window kept its own database under <db dir>/scoped/<name>/. The
// server brings each one into the main database once, when it starts and before its manager
// reads the main one (docs/server.md §9). The old databases are never changed or deleted; the
// main database records which ones came over.

// scopedBusy is a scoped database an older dxh still had open when the server started.
type scopedBusy struct {
	name string
	pid  int
	db   string
}

// importScopedDBs brings every scoped database next to dbPath that hasn't come over yet (or
// changed since) into it. The caller holds dbPath's lock (owns says the kernel confirmed it)
// and hasn't opened it yet. A scoped database still open in an older dxh is left exactly as it
// is and returned, to come over at a later start. Nothing here stops the server: a failure is
// logged and that database waits for the next start.
func importScopedDBs(dbPath string, owns bool, logf func(string, ...any)) []scopedBusy {
	root := filepath.Join(filepath.Dir(dbPath), "scoped")
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if fi, err := os.Stat(filepath.Join(root, e.Name(), "dxh.db")); e.IsDir() && err == nil && fi.Mode().IsRegular() {
			names = append(names, e.Name())
		}
	}
	if len(names) == 0 {
		return nil
	}
	if !owns {
		logf("couldn't confirm this server owns %s; leaving `dxh .` databases for the next start", shortHomeDir(dbPath))
		return nil
	}
	sort.Strings(names)
	st, err := store.Open(dbPath)
	if err != nil {
		logf("bringing over `dxh .` databases: %v", err)
		return nil
	}
	defer st.Close()
	work := filepath.Join(filepath.Dir(dbPath), "backups")
	backup := ""
	imported := 0
	defer func() {
		// A backup for nothing would be taken again at every start while a database fails.
		if backup != "" && imported == 0 {
			removeDBFiles(backup)
		}
	}()
	var busy []scopedBusy
	for _, name := range names {
		scDB := filepath.Join(root, name, "dxh.db")
		if done, err := st.ScopedImported(name, scopedSig(scDB)); err != nil || done {
			if err != nil {
				logf("bringing over %s: %v", name, err)
			}
			continue
		}
		release, sole, confirmed, owner := acquireServerLock(scDB)
		if !sole {
			busy = append(busy, scopedBusy{name: name, pid: owner.PID, db: scDB})
			logf("%s is still open in an older dxh (pid %d); its sessions come over once that window quits and the server starts again",
				name, owner.PID)
			continue
		}
		if !confirmed {
			release()
			logf("bringing over %s: couldn't lock it; leaving it for the next start", name)
			continue
		}
		if backup == "" {
			if err := os.MkdirAll(work, 0o700); err != nil {
				release()
				logf("bringing over `dxh .` databases: %v; leaving them for the next start", err)
				return busy
			}
			path := freePath(filepath.Join(work, "dxh-"+time.Now().Format("20060102-150405")), "-before-scoped-import.db")
			if err := st.Snapshot(path); err != nil {
				release()
				removeDBFiles(path)
				logf("backing up %s before bringing over `dxh .` databases: %v; leaving them for the next start", shortHomeDir(dbPath), err)
				return busy
			}
			backup = path
		}
		res, err := importOneScoped(st, scDB, filepath.Join(work, ".import-"+name+".db"), name)
		release()
		if err != nil {
			logf("bringing over %s: %v; leaving it for the next start", name, err)
			continue
		}
		if imported == 0 {
			logf("backed up %s to %s before bringing over `dxh .` databases", shortHomeDir(dbPath), shortHomeDir(backup))
		}
		imported++
		revived := ""
		if res.Revived > 0 {
			revived = fmt.Sprintf(" (%s killed here but used there since, brought back)", countNoun(res.Revived, "session"))
		}
		logf("brought over %s: %d sessions already here%s, %d new, %d empty ones left out, %d notes, %d paused to pick back up",
			name, res.Merged, revived, res.Added, res.Skipped, res.Notes, res.Paused)
	}
	return busy
}

// importOneScoped copies the scoped database scDB to tmp, brings the copy up to the current
// schema, and merges it into st. The copy is removed after. The caller holds scDB's lock, so
// the files the mark records are the ones copied.
func importOneScoped(st *store.Store, scDB, tmp, name string) (store.ScopedImport, error) {
	removeDBFiles(tmp)
	defer removeDBFiles(tmp)
	sig := scopedSig(scDB)
	if err := store.SnapshotFile(scDB, tmp); err != nil {
		return store.ScopedImport{}, err
	}
	cp, err := store.Open(tmp)
	if err != nil {
		return store.ScopedImport{}, err
	}
	cp.Close()
	return st.ImportScoped(tmp, name, sig, time.Now())
}

// scopedSig describes a scoped database's files (size and modification time of the database
// and its write-ahead log). It changes when an older dxh writes to it again.
func scopedSig(db string) string {
	sig := ""
	for _, p := range []string{db, db + "-wal"} {
		if fi, err := os.Stat(p); err == nil {
			sig += fmt.Sprintf("%d@%d;", fi.Size(), fi.ModTime().UnixNano())
		} else {
			sig += "-;"
		}
	}
	return sig
}

// freePath is base+ext, or base-2+ext and so on when that exists already.
func freePath(base, ext string) string {
	path := base + ext
	for n := 2; ; n++ {
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			return path
		}
		path = fmt.Sprintf("%s-%d%s", base, n, ext)
	}
}

func removeDBFiles(path string) {
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		_ = os.Remove(path + suffix)
	}
}

// scopedWaiting watches the scoped databases an older dxh held when the server started. Once
// one is free (that window quit), the server restarts when idle and brings it over then: the
// manager reads the database only at start.
type scopedWaiting struct {
	mu    sync.Mutex
	busy  []scopedBusy
	asked bool
}

// check reports whether one of the databases it waits for is free now, once.
func (w *scopedWaiting) check() (string, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.asked {
		return "", false
	}
	for _, b := range w.busy {
		if lockFree(b.db + ".lock") {
			w.asked = true
			return b.name, true
		}
	}
	return "", false
}

// watch checks every `every` for one of the databases to be free, and calls free with its name
// when one is, once: a window attaching checks too, and an older `dxh .` window may quit with
// none attaching after. It returns then, when quit closes, or at once with nothing to wait for.
func (w *scopedWaiting) watch(every time.Duration, quit <-chan struct{}, free func(name string)) {
	w.mu.Lock()
	idle := len(w.busy) == 0
	w.mu.Unlock()
	if idle {
		return
	}
	tick := time.NewTicker(every)
	defer tick.Stop()
	for {
		select {
		case <-quit:
			return
		case <-tick.C:
		}
		name, ok := w.check()
		if ok {
			free(name)
			return
		}
		w.mu.Lock()
		asked := w.asked
		w.mu.Unlock()
		if asked {
			return
		}
	}
}

// lockFree reports whether nobody holds the flock on path, without taking it for longer than
// the check or writing to the file.
func lockFree(path string) bool {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return false
	}
	_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
	return true
}
