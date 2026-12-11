package review

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/livetemplate/prereview/internal/flock"
)

// Compaction removes the versions a write loop left behind. Two servers that
// generate a file differently rewrite each other's output for as long as both
// run, and every rewrite is a version: a library's timeline reached 173,704
// entries holding 37 distinct states. Such a history is a short cycle of states
// repeated, so a run of repeats shrinks to its first cycle and its end, and
// every distinct state stays restorable.
const (
	// compactMinBytes is the timeline size below which Compact does nothing: a
	// history that small costs nothing to read, and most never loop.
	compactMinBytes = 1 << 20
	// compactMaxCycle is the longest cycle looked for, in versions.
	compactMaxCycle = 4
	// compactMinRepeats is how many times a cycle must repeat to count as a loop.
	// An edit and its undo repeat a state once; nobody does it three times running.
	compactMinRepeats = 3
)

// Compact rewrites a timeline over compactMinBytes without its repeated cycles
// and returns how many versions it dropped. The kept versions are renumbered,
// because a version's seq is its position in the timeline (Restore, and servers
// from before compaction, index by it). Blobs are left alone.
func (s *VersionStore) Compact() (dropped int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	unlock, err := flock.Lock(filepath.Join(s.root, ".lock"))
	if err != nil {
		return 0, err
	}
	defer unlock()
	// Under the lock: another server may have compacted while this one waited.
	if fi, err := os.Stat(s.timelinePath()); err != nil || fi.Size() < compactMinBytes {
		return 0, nil
	}
	cps, err := s.checkpointsLocked()
	if err != nil {
		return 0, err
	}
	keep := withoutCycles(cps)
	if len(keep) == len(cps) {
		return 0, nil
	}
	var buf bytes.Buffer
	for seq, i := range keep {
		cp := cps[i]
		cp.Seq = seq
		line, err := json.Marshal(cp)
		if err != nil {
			return 0, fmt.Errorf("marshal checkpoint: %w", err)
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}
	if err := writeFileAtomicVersions(s.timelinePath(), buf.Bytes()); err != nil {
		return 0, err
	}
	s.tailFP = ""
	return len(cps) - len(keep), nil
}

// withoutCycles is the indexes of cps to keep, in order. A run of versions that
// repeats a cycle of p states compactMinRepeats times or more keeps its first p
// versions, then as many of its last as it takes to end on the state the run
// ended on. A version with a changelog is never part of a repeat: somebody
// described it, so it starts a run of its own.
func withoutCycles(cps []Checkpoint) []int {
	states := make([]int, len(cps))
	ids := map[string]int{}
	for i, cp := range cps {
		k := stateKey(cp)
		id, ok := ids[k]
		if !ok {
			id = len(ids)
			ids[k] = id
		}
		states[i] = id
	}
	keep := make([]int, 0, len(cps))
	for i := 0; i < len(cps); {
		period, length := 0, 0
		for p := 2; p <= compactMaxCycle; p++ {
			j := i + p
			for j < len(cps) && states[j] == states[j-p] && cps[j].Changelog == "" {
				j++
			}
			if l := j - i; l >= compactMinRepeats*p && l > length {
				period, length = p, l
			}
		}
		if period == 0 {
			keep = append(keep, i)
			i++
			continue
		}
		for k := i; k < i+period; k++ {
			keep = append(keep, k)
		}
		// The run ends rest versions into a cycle. A whole cycle (rest == period-1)
		// ends on the state the first cycle ended on, so nothing more is needed.
		end := i + length - 1
		if rest := (length - 1) % period; rest != period-1 {
			for k := end - rest; k <= end; k++ {
				keep = append(keep, k)
			}
		}
		i = end + 1
	}
	return keep
}

// stateKey identifies a checkpoint's whole scope: every path with its content.
func stateKey(cp Checkpoint) string {
	parts := make([]string, len(cp.Files))
	for i, fv := range cp.Files {
		parts[i] = fv.Path + "\x00" + fv.SHA
	}
	sort.Strings(parts)
	return strings.Join(parts, "\x01")
}
