package task

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"strings"

	"github.com/carrie-proane/HelpHive/backend/internal/geo"
	"github.com/carrie-proane/HelpHive/backend/internal/trust"
)

const VerificationRadiusKM = 0.1

var (
	ErrAlreadyConfirmed     = errors.New("you have already confirmed this task")
	ErrNotVerifiable        = errors.New("this task is not awaiting verification")
	ErrVerificationResolved = errors.New("this task already has a verification decision")
)

type ConfirmationCoordinates struct {
	Latitude  *float64
	Longitude *float64
}

func (c ConfirmationCoordinates) Validate() error {
	if !validOptionalCoordinate(c.Latitude, 90) || !validOptionalCoordinate(c.Longitude, 180) {
		return ErrInvalidReportGPS
	}
	return nil
}

func validOptionalCoordinate(value *float64, limit float64) bool {
	return value == nil || (!math.IsNaN(*value) && math.Abs(*value) <= limit)
}

func (c ConfirmationCoordinates) VerifiedPosition(deviceTimestamp string) (geo.Coordinates, error) {
	if c.Latitude == nil || c.Longitude == nil || strings.TrimSpace(deviceTimestamp) == "" {
		return geo.Coordinates{}, ErrMissingReportGPS
	}
	if err := c.Validate(); err != nil {
		return geo.Coordinates{}, err
	}
	return geo.Coordinates{Latitude: *c.Latitude, Longitude: *c.Longitude}, nil
}

// ReportFingerprint keeps the Node hash format so older saved reports resolve
// to the same task when a client retries.
func ReportFingerprint(reporterID string, coordinates geo.Coordinates, deviceTimestamp, mediaURL string) string {
	lat, _ := json.Marshal(coordinates.Latitude + 0)
	lng, _ := json.Marshal(coordinates.Longitude + 0)
	hash := sha256.Sum256([]byte(reporterID + string(lat) + string(lng) + strings.TrimSpace(deviceTimestamp) + strings.TrimSpace(mediaURL)))
	return hex.EncodeToString(hash[:])
}

func (w Work) AwaitingVerification() bool {
	if w.IsComplete() {
		return false
	}
	switch w.Status {
	case StatusPending, StatusConfirmed, StatusAutoAccepted:
		return true
	default:
		return false
	}
}

func VerificationStatus(reporterTrust float64, confirmationCount int) Status {
	return Status(trust.EvaluateTaskStatus(reporterTrust, confirmationCount))
}
