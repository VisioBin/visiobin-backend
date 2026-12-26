package services

import (
	"math"
	"testing"
	"time"

	"github.com/ifauze/visiobin/internal/models"
)

// simulate returns one reading every 5 seconds, like the ESP32 does.
func simulate(hours float64, volumeAt func(hour float64, i int) float64) []models.SensorReading {
	start := time.Date(2026, 12, 23, 0, 0, 0, 0, time.UTC)
	var readings []models.SensorReading
	for i := 0; i < int(hours*720); i++ {
		vol := volumeAt(float64(i)/720, i)
		if math.IsNaN(vol) { // unit is off
			continue
		}
		readings = append(readings, models.SensorReading{
			VolumeOrganicPct: &vol,
			RecordedAt:       start.Add(time.Duration(i) * 5 * time.Second),
		})
	}
	return readings
}

func TestCalculateFillRate(t *testing.T) {
	jitter := func(i int) float64 { return float64(i%3-1) * 0.4 }
	tests := []struct {
		name     string
		readings []models.SensorReading
		want     float64
	}{
		{"steady fill with jitter", simulate(24, func(h float64, i int) float64 { return 2*h + jitter(i) }), 2},
		{"idle with jitter", simulate(24, func(_ float64, i int) float64 { return 1 + jitter(i) }), 0},
		{"idle with load cell spikes", simulate(24, func(_ float64, i int) float64 {
			if i%20 == 0 {
				return 10.6
			}
			return 0
		}), 0},
		{"emptied every ten hours", simulate(40, func(h float64, _ int) float64 { return 8 * math.Mod(h, 10) }), 8},
		{"time while the unit is off is ignored", simulate(30, func(h float64, _ int) float64 {
			if h > 8 && h < 18 {
				return math.NaN()
			}
			return 3 * h
		}), 3},
		{"no readings", nil, 0},
		{"too few readings", simulate(0.002, func(_ float64, _ int) float64 { return 5 }), 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := (&ForecastService{}).calculateFillRate(tt.readings, func(r models.SensorReading) *float64 { return r.VolumeOrganicPct })
			if math.Abs(got-tt.want) > 0.15 {
				t.Errorf("calculateFillRate() = %v, want about %v", got, tt.want)
			}
		})
	}
}
