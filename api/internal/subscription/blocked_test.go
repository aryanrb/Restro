package subscription

import (
	"testing"

	"github.com/oneaccord/restro/api/gen/restaurant/v1/restaurantv1connect"
)

// Seating a booking opens a new order, so a paused restaurant may not do it.
func TestPausedBlocksSeatingAReservation(t *testing.T) {
	if !blocked[restaurantv1connect.ReservationServiceSeatReservationProcedure] {
		t.Fatal("SeatReservation creates an order but is not blocked while paused")
	}
}
