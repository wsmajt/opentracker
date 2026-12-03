package history

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"opentracker/internal/snapshot"
)

const (
	schemaVersion = 1
	retention     = 14 * 24 * time.Hour
	maxRecords    = 2048
	maxFileBytes  = 8 << 20
	fileName      = "history.json"
)

type History struct {
	SchemaVersion int           `json:"schemaVersion"`
	Observations  []Observation `json:"observations"`
}

type Store struct{ dir string }

func NewStore(dir string) *Store { return &Store{dir: dir} }

func DefaultStore() (*Store, error) {
	state := os.Getenv("XDG_STATE_HOME")
	if filepath.IsAbs(state) {
		if state != filepath.Clean(state) {
			return nil, errors.New("XDG_STATE_HOME must be a clean path")
		}
	} else {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, err
		}
		state = filepath.Join(home, ".local", "state")
	}
	return NewStore(filepath.Join(state, "opentracker", "history")), nil
}

// Record accepts fresh fetch results. Only the caller can verify provenance before assigning source IDs.
func (s *Store) Record(report snapshot.Report, now time.Time) error {
	if report.SchemaVersion != snapshot.SchemaVersion {
		return errors.New("unsupported snapshot version")
	}
	pending := make(map[dayKey]Observation)
	for _, observation := range report.Observations {
		if o, ok := fromSnapshot(observation, now); ok {
			putLatest(pending, o)
		}
	}
	if len(pending) == 0 {
		return nil
	}
	dir, err := openDirectory(s.dir, true)
	if err != nil {
		return err
	}
	defer dir.close()
	lock, err := dir.lock()
	if err != nil {
		return err
	}
	defer func() { _ = lock.Close() }()

	current, err := dir.load()
	if err != nil {
		return err
	}
	for _, o := range current.Observations {
		if retained(o.ObservedAt, now) || o.ObservedAt.After(now) {
			putLatest(pending, o)
		}
	}
	points := make([]Observation, 0, len(pending))
	for _, o := range pending {
		points = append(points, o)
	}
	sortObservations(points)
	if len(points) > maxRecords {
		points = points[:maxRecords]
	}
	return dir.write(History{SchemaVersion: schemaVersion, Observations: points})
}

func (s *Store) Read(now time.Time) (History, error) {
	dir, err := openDirectory(s.dir, false)
	if errors.Is(err, os.ErrNotExist) {
		return emptyHistory(), nil
	}
	if err != nil {
		return History{}, err
	}
	defer dir.close()
	h, err := dir.load()
	if err != nil {
		return History{}, err
	}
	h.Observations = slices.DeleteFunc(h.Observations, func(o Observation) bool { return !retained(o.ObservedAt, now) })
	sortObservations(h.Observations)
	return h, nil
}

func retained(observed, now time.Time) bool {
	return !observed.IsZero() && observed.After(now.Add(-retention)) && !observed.After(now)
}

type dayKey struct{ provider, source, day string }

func putLatest(points map[dayKey]Observation, o Observation) {
	key := dayKey{o.Provider, o.SourceID, o.ObservedAt.UTC().Format(time.DateOnly)}
	if p, ok := points[key]; !ok || o.ObservedAt.After(p.ObservedAt) {
		points[key] = o
	}
}

func sortObservations(points []Observation) {
	slices.SortFunc(points, func(a, b Observation) int {
		if c := b.ObservedAt.Compare(a.ObservedAt); c != 0 {
			return c
		}
		if c := strings.Compare(a.Provider, b.Provider); c != 0 {
			return c
		}
		return strings.Compare(a.SourceID, b.SourceID)
	})
}

func emptyHistory() History {
	return History{SchemaVersion: schemaVersion, Observations: []Observation{}}
}

func (dir directory) load() (History, error) {
	empty := emptyHistory()
	f, err := dir.openHistory()
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return History{}, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return History{}, err
	}
	if len(data) > maxFileBytes {
		return History{}, errors.New("history file is too large")
	}
	var h History
	if json.Unmarshal(data, &h) != nil || h.SchemaVersion != schemaVersion || len(h.Observations) > maxRecords {
		return History{}, errors.New("invalid history file")
	}
	points := make(map[dayKey]Observation, len(h.Observations))
	for _, row := range h.Observations {
		if validIdentity(row.Provider, row.SourceID) && !row.ObservedAt.IsZero() {
			if clean := sanitize(row); clean.hasMetrics() {
				putLatest(points, clean)
			}
		}
	}
	for _, row := range points {
		empty.Observations = append(empty.Observations, row)
	}
	return empty, nil
}

func (dir directory) write(h History) error {
	data, err := json.Marshal(h)
	if err != nil {
		return err
	}
	if len(data) > maxFileBytes {
		return errors.New("history file is too large")
	}
	return dir.replace(data)
}
