// Package usecase implements the application logic: fleet status, ground
// tracks and contact (pass) prediction. It depends only on the domain package
// and on the interfaces below. Concrete adapters live in infrastructure/.
package usecase

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/crabxmz/stallite_practice/backend/internal/domain"
)

// SatelliteRepository provides the current orbital elements of the fleet.
type SatelliteRepository interface {
	List(ctx context.Context) ([]domain.Satellite, error)
	Get(ctx context.Context, noradID int) (domain.Satellite, error)
}

// StationRepository provides the ground station network.
type StationRepository interface {
	List(ctx context.Context) ([]domain.GroundStation, error)
	Get(ctx context.Context, id string) (domain.GroundStation, error)
}

// Propagator turns orbital elements into an Orbit that can be evaluated at
// any time. Prepare is done once per satellite per request, because model
// initialisation is much more expensive than a single evaluation.
type Propagator interface {
	Prepare(sat domain.Satellite) (Orbit, error)
}

// Orbit evaluates a prepared orbit model. Implementations must be safe for
// concurrent use.
type Orbit interface {
	StateAt(t time.Time) (domain.State, error)
	LookAnglesAt(t time.Time, station domain.GroundStation) (domain.LookAngles, error)
}

// ValidationError marks a request that is invalid. The HTTP layer maps it to 400.
type ValidationError struct{ Msg string }

func (e *ValidationError) Error() string { return e.Msg }

func invalid(format string, args ...any) error {
	return &ValidationError{Msg: fmt.Sprintf(format, args...)}
}

// IsValidation reports whether err is (or wraps) a ValidationError.
func IsValidation(err error) bool {
	var v *ValidationError
	return errors.As(err, &v)
}
