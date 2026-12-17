package hub

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// Calibrator turns measured throughput into a correction factor for the cost
// model. The planner's constants come from published benchmarks; real hardware
// differs (thermals, PCIe lanes, memory quality), so every completed request
// updates an exponential moving average per (node-set, kind, quant). The next
// plan for the same shape uses the measured value instead of the estimate.
type Calibrator struct {
	mu    sync.Mutex
	obs   map[string]*observation
	path  string
	dirty bool
}

type observation struct {
	// Key is a stable identifier: kind|quant|sorted-node-ids.
	Key string `json:"key"`
	// Measured is the EMA of observed tokens/second.
	Measured float64 `json:"measured"`
	// Samples is how many measurements went into Measured.
	Samples int `json:"samples"`
	// Predicted is the EMA of what the planner guessed at deploy time, so the
	// ratio Measured/Predicted is the correction factor.
	Predicted float64 `json:"predicted"`
	// LastSeen is when this observation was last updated.
	LastSeen time.Time `json:"lastSeen"`
}

// Ratio is how much faster (or slower) reality is than the estimate.
func (o *observation) Ratio() float64 {
	if o.Predicted <= 0 || o.Measured <= 0 {
		return 1
	}
	return o.Measured / o.Predicted
}

func NewCalibrator(path string) *Calibrator {
	c := &Calibrator{obs: map[string]*observation{}, path: path}
	c.load()
	return c
}

// Key builds the lookup key for a deployment shape.
func Key(kind, quant string, nodes []string) string {
	sorted := append([]string(nil), nodes...)
	sort.Strings(sorted)
	b, _ := json.Marshal(sorted)
	return kind + "|" + quant + "|" + string(b)
}

// Record adds one measurement. `measured` is tokens/second observed during a
// real request; `predicted` is what the plan claimed. Both are smoothed.
func (c *Calibrator) Record(kind, quant string, nodes []string, measured, predicted float64) {
	if measured <= 0 {
		return
	}
	key := Key(kind, quant, nodes)
	c.mu.Lock()
	defer c.mu.Unlock()
	o, ok := c.obs[key]
	if !ok {
		o = &observation{Key: key, Measured: measured, Predicted: predicted, Samples: 1}
		c.obs[key] = o
	} else {
		const alpha = 0.25 // weight the newest quarter of the history
		o.Measured = o.Measured*(1-alpha) + measured*alpha
		if predicted > 0 {
			o.Predicted = o.Predicted*(1-alpha) + predicted*alpha
		}
		o.Samples++
	}
	o.LastSeen = time.Now()
	c.dirty = true
}

// Factor returns the correction the planner should apply for a shape. It is
// clamped to [0.25, 4] so a single anomalous request cannot distort planning,
// and it stays at 1 until there is enough evidence to trust it.
func (c *Calibrator) Factor(kind, quant string, nodes []string) float64 {
	key := Key(kind, quant, nodes)
	c.mu.Lock()
	defer c.mu.Unlock()
	o, ok := c.obs[key]
	if !ok || o.Samples < 3 {
		return 1
	}
	r := o.Ratio()
	if r < 0.25 {
		return 0.25
	}
	if r > 4 {
		return 4
	}
	return r
}

// Snapshot returns the observations for the UI's calibration panel.
func (c *Calibrator) Snapshot() []observation {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]observation, 0, len(c.obs))
	for _, o := range c.obs {
		out = append(out, *o)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].LastSeen.After(out[j].LastSeen) })
	return out
}

// Flush persists observations if they changed.
func (c *Calibrator) Flush() {
	c.mu.Lock()
	if !c.dirty || c.path == "" {
		c.mu.Unlock()
		return
	}
	out := make([]observation, 0, len(c.obs))
	for _, o := range c.obs {
		out = append(out, *o)
	}
	c.dirty = false
	c.mu.Unlock()

	b, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(c.path), 0o755)
	tmp := c.path + ".tmp"
	if os.WriteFile(tmp, b, 0o644) == nil {
		_ = os.Rename(tmp, c.path)
	}
}

func (c *Calibrator) load() {
	if c.path == "" {
		return
	}
	b, err := os.ReadFile(c.path)
	if err != nil {
		return
	}
	var out []observation
	if json.Unmarshal(b, &out) != nil {
		return
	}
	c.mu.Lock()
	for i := range out {
		c.obs[out[i].Key] = &out[i]
	}
	c.mu.Unlock()
}

// observe is the single entry point the streaming loop uses. It is a no-op
// until enough tokens have been generated to measure a stable rate.
func (c *Calibrator) observe(kind, quant string, nodes []string, tokens int, firstAt, lastAt time.Time, predicted float64) {
	if c == nil || tokens < 8 || firstAt.IsZero() || lastAt.IsZero() {
		return
	}
	elapsed := lastAt.Sub(firstAt).Seconds()
	if elapsed <= 0.05 {
		return
	}
	c.Record(kind, quant, nodes, float64(tokens)/elapsed, predicted)
}
