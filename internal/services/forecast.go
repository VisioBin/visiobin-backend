package services

import (
	"context"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/ifauze/visiobin/internal/models"
	"github.com/ifauze/visiobin/internal/repository"
)

type ForecastService struct {
	telemetryRepo *repository.TelemetryRepository
	binRepo       *repository.BinRepository
	userRepo      *repository.UserRepository
	notifSvc      *NotificationService
	broadcaster   *Broadcaster
}

func NewForecastService(
	tr *repository.TelemetryRepository,
	br *repository.BinRepository,
	ur *repository.UserRepository,
	ns *NotificationService,
	bc *Broadcaster,
) *ForecastService {
	return &ForecastService{
		telemetryRepo: tr,
		binRepo:       br,
		userRepo:      ur,
		notifSvc:      ns,
		broadcaster:   bc,
	}
}

func (s *ForecastService) EstimateTimeFull(ctx context.Context, binID string) (*models.ForecastResult, error) {
	readings, err := s.telemetryRepo.GetForecastData(ctx, binID, 7)
	if err != nil {
		return nil, err
	}

	result := &models.ForecastResult{BinID: binID}

	if len(readings) < 2 {
		if len(readings) == 1 {
			if readings[0].VolumeOrganicPct != nil {
				result.CurrentVolumeOrganic = *readings[0].VolumeOrganicPct
			}
			if readings[0].VolumeInorganicPct != nil {
				result.CurrentVolumeInorganic = *readings[0].VolumeInorganicPct
			}
		}
		return result, nil
	}

	latest := readings[len(readings)-1]
	if latest.VolumeOrganicPct != nil {
		result.CurrentVolumeOrganic = *latest.VolumeOrganicPct
	}
	if latest.VolumeInorganicPct != nil {
		result.CurrentVolumeInorganic = *latest.VolumeInorganicPct
	}

	organicRate := s.calculateFillRate(readings, func(sr models.SensorReading) *float64 {
		return sr.VolumeOrganicPct
	})
	inorganicRate := s.calculateFillRate(readings, func(sr models.SensorReading) *float64 {
		return sr.VolumeInorganicPct
	})

	result.FillRateOrganicPerHr = organicRate
	result.FillRateInorganicPerHr = inorganicRate

	now := time.Now()

	if organicRate > 0 && result.CurrentVolumeOrganic < 100 {
		hoursLeft := (100 - result.CurrentVolumeOrganic) / organicRate
		estimatedTime := now.Add(time.Duration(hoursLeft * float64(time.Hour)))
		result.EstimatedFullOrganic = &estimatedTime
		result.HoursUntilFullOrganic = &hoursLeft
	}

	if inorganicRate > 0 && result.CurrentVolumeInorganic < 100 {
		hoursLeft := (100 - result.CurrentVolumeInorganic) / inorganicRate
		estimatedTime := now.Add(time.Duration(hoursLeft * float64(time.Hour)))
		result.EstimatedFullInorganic = &estimatedTime
		result.HoursUntilFullInorganic = &hoursLeft
	}

	return result, nil
}

const (
	fillRateBucket = 10 * time.Minute
	// Buckets with fewer readings cannot outvote a single load cell spike.
	minBucketReadings = 3
	// A larger drop between buckets means the compartment was emptied.
	emptiedDropPct = 5.0
	// Longer gaps mean the unit was off, so they count as neither fill nor time.
	maxBucketGap = 2 * fillRateBucket
)

// calculateFillRate returns the net fill in percent per hour of operation.
// Load cells jitter and spike, so it compares 10-minute medians and lets small
// ups and downs cancel out. Readings must be sorted by time.
func (s *ForecastService) calculateFillRate(readings []models.SensorReading, getVolume func(models.SensorReading) *float64) float64 {
	var netIncrease, totalHours, prevVol float64
	var prevStart, start time.Time
	var bucket []float64

	closeBucket := func() {
		if len(bucket) < minBucketReadings {
			return
		}
		sort.Float64s(bucket)
		vol := bucket[len(bucket)/2]
		if gap := start.Sub(prevStart); !prevStart.IsZero() && gap <= maxBucketGap {
			totalHours += gap.Hours()
			if diff := vol - prevVol; diff > -emptiedDropPct {
				netIncrease += diff
			}
		}
		prevStart, prevVol = start, vol
	}

	for _, r := range readings {
		vol := getVolume(r)
		if vol == nil {
			continue
		}
		if t := r.RecordedAt.Truncate(fillRateBucket); !t.Equal(start) {
			closeBucket()
			start, bucket = t, bucket[:0]
		}
		bucket = append(bucket, *vol)
	}
	closeBucket()

	if totalHours == 0 || netIncrease <= 0 {
		return 0
	}
	return math.Round(netIncrease/totalHours*100) / 100
}

func (s *ForecastService) CheckThresholds(ctx context.Context, reading *models.SensorReading, alertRepo *repository.AlertRepository) {
	// Ambil data bin lengkap untuk notifikasi yang lebih informatif
	binName := reading.BinID
	location := "Lokasi tidak diketahui"
	if bin, err := s.binRepo.GetByID(ctx, reading.BinID); err == nil {
		binName = bin.Name
		location = bin.Location
	}

	// Volume Checks
	s.checkVolume(ctx, alertRepo, reading.BinID, binName, location, "ORGANIK", reading.VolumeOrganicPct)
	s.checkVolume(ctx, alertRepo, reading.BinID, binName, location, "ANORGANIK", reading.VolumeInorganicPct)

	// Ammonia Checks
	if reading.GasAmoniaPpm != nil {
		gas := *reading.GasAmoniaPpm
		if gas >= 50 {
			if s.createAlert(ctx, alertRepo, reading.BinID, "gas_critical", "Kadar amonia TINGGI (>50 ppm)! Sampah organik membusuk.", "critical") {
				s.notifSvc.NotifyGasAlert(ctx, reading.BinID, binName, location, gas)
			}
		} else if gas >= 25 {
			if s.createAlert(ctx, alertRepo, reading.BinID, "gas_warning", "Kadar amonia meningkat (>25 ppm)", "warning") {
				s.notifSvc.NotifyGasAlert(ctx, reading.BinID, binName, location, gas)
			}
		}
	}
}

func (s *ForecastService) checkVolume(ctx context.Context, alertRepo *repository.AlertRepository, binID, binName, location, label string, volPtr *float64) {
	if volPtr == nil {
		return
	}

	vol := *volPtr
	// The stored alert_type carries the compartment so dedupe is per
	// compartment: a full organic side must not suppress the inorganic
	// side's alert (they share the generic volume_* families).
	compartment := strings.ToLower(label)
	if vol >= 95 {
		msg := fmt.Sprintf("Kompartemen %s hampir penuh (>95%%)!", label)
		alertType := "volume_critical_" + compartment
		if s.createAlert(ctx, alertRepo, binID, alertType, msg, "critical") {
			s.notifSvc.NotifyVolumeAlert(ctx, s.userRepo, binID, binName, location, alertType, "critical", vol)
		}
	} else if vol >= 80 {
		msg := fmt.Sprintf("Volume kompartemen %s melebihi 80%%", label)
		alertType := "volume_high_" + compartment
		if s.createAlert(ctx, alertRepo, binID, alertType, msg, "warning") {
			s.notifSvc.NotifyVolumeAlert(ctx, s.userRepo, binID, binName, location, alertType, "warning", vol)
		}
	}
}

// createAlert stores an alert unless an unread one with the same type for
// the same bin exists within 15 minutes. It reports whether a row was
// actually created so callers only push-notify (and dashboards only toast)
// for new alerts, never for every telemetry reading past the threshold.
func (s *ForecastService) createAlert(ctx context.Context, alertRepo *repository.AlertRepository, binID, alertType, message, severity string) bool {
	if exists, err := alertRepo.HasRecentUnread(ctx, binID, alertType, 15); err == nil && exists {
		return false
	}
	alert, err := alertRepo.Create(ctx, binID, alertType, message, severity)
	if err != nil {
		log.Printf("Alert Error [%s]: %v", alertType, err)
		return false
	}
	if s.broadcaster != nil {
		s.broadcaster.Broadcast(map[string]interface{}{
			"event": "alert_created",
			"data":  alert,
		})
	}
	return true
}

