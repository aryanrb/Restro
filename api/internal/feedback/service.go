// Package feedback is customer ratings (feedback.proto): a public rating page
// keyed by the bill's feedback token, one rating per bill, and an owner/manager
// summary and list.
package feedback

import (
	"context"
	"errors"
	"math"
	"strings"
	"time"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.uber.org/zap"

	restaurantv1 "github.com/oneaccord/restro/api/gen/restaurant/v1"
	"github.com/oneaccord/restro/api/internal/auth"
	"github.com/oneaccord/restro/api/internal/connecterr"
	"github.com/oneaccord/restro/api/internal/db/sqlc"
	"github.com/oneaccord/restro/api/internal/dbx"
	"github.com/oneaccord/restro/api/internal/shift"
	"github.com/oneaccord/restro/api/internal/tenant"
)

// MaxComment is the longest comment kept (characters, after trimming).
const MaxComment = 500

type Service struct {
	pool *pgxpool.Pool
	q    *sqlc.Queries
	log  *zap.Logger
}

func NewService(pool *pgxpool.Pool, log *zap.Logger) *Service {
	return &Service{pool: pool, q: sqlc.New(pool), log: log}
}

func notFound() *connecterr.Error { return connecterr.NotFound("unknown rating link") }

// enter resolves a rating token across restaurants (tokens are global, so the
// lookup is unscoped) and returns ctx acting for the bill's restaurant.
func (s *Service) enter(ctx context.Context, token string) (context.Context, sqlc.FeedbackInvoiceByTokenRow, error) {
	token = strings.TrimSpace(token)
	if token == "" || len(token) > 64 {
		return ctx, sqlc.FeedbackInvoiceByTokenRow{}, notFound()
	}
	inv, err := s.q.FeedbackInvoiceByToken(tenant.Unscoped(ctx), dbx.Text(token))
	if errors.Is(err, pgx.ErrNoRows) {
		return ctx, inv, notFound()
	}
	if err != nil {
		return ctx, inv, connecterr.Internal(err)
	}
	return tenant.WithRestaurant(ctx, inv.RestaurantID), inv, nil
}

// OpenRatingLink is public: who to thank, and whether the bill is rated already.
func (s *Service) OpenRatingLink(ctx context.Context, token string) (*restaurantv1.RatingLink, error) {
	ctx, inv, err := s.enter(ctx, token)
	if err != nil {
		return nil, err
	}
	rated, err := s.q.RatingExistsForInvoice(ctx, inv.ID)
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	return &restaurantv1.RatingLink{
		RestaurantName: &restaurantv1.LocalText{En: inv.SellerNameEn, Ne: inv.SellerNameNe}, Place: inv.Place, Rated: rated,
	}, nil
}

// SubmitRating is public: one rating per bill (ALREADY_HANDLED after that).
func (s *Service) SubmitRating(ctx context.Context, req *restaurantv1.SubmitRatingRequest) error {
	ctx, inv, err := s.enter(ctx, req.GetToken())
	if err != nil {
		return err
	}
	rated, err := s.q.RatingExistsForInvoice(ctx, inv.ID)
	if err != nil {
		return connecterr.Internal(err)
	}
	if rated {
		return alreadyRated()
	}
	for field, v := range map[string]int32{"food": req.GetFood(), "service": req.GetService(), "speed": req.GetSpeed()} {
		if v < 1 || v > 5 {
			return connecterr.Invalid(field, "a score is 1 to 5")
		}
	}
	comment := strings.TrimSpace(req.GetComment())
	if utf8.RuneCountInString(comment) > MaxComment {
		return connecterr.Invalid("comment", "comment is too long")
	}
	phone, ok := auth.NormalisePhone(req.GetPhone())
	if !ok {
		return connecterr.Invalid("phone", "not a Nepali phone number")
	}
	lang := "en"
	if req.GetLanguage() == restaurantv1.Language_LANGUAGE_NE {
		lang = "ne"
	}
	n, err := s.q.CreateRating(ctx, sqlc.CreateRatingParams{
		InvoiceID: inv.ID, Food: int16(req.GetFood()), Service: int16(req.GetService()), Speed: int16(req.GetSpeed()),
		Comment: comment, Phone: phone, Language: lang,
	})
	if err != nil {
		return connecterr.Internal(err)
	}
	if n == 0 { // a concurrent rating of the same bill won
		return alreadyRated()
	}
	return nil
}

func alreadyRated() *connecterr.Error {
	return connecterr.New(connect.CodeFailedPrecondition, restaurantv1.ErrorReason_ERROR_REASON_ALREADY_HANDLED, "this bill has been rated already")
}

func (s *Service) between(ctx context.Context, r *restaurantv1.RatingsRangeRequest) ([]*restaurantv1.Rating, error) {
	if _, err := auth.RequireManager(ctx); err != nil {
		return nil, err
	}
	if r.GetToUnix() < r.GetFromUnix() {
		return nil, connecterr.Invalid("to_unix", "the range ends before it starts")
	}
	rows, err := s.q.ListRatingsBetween(ctx, sqlc.ListRatingsBetweenParams{
		FromAt: time.Unix(r.GetFromUnix(), 0), ToAt: time.Unix(r.GetToUnix(), 0),
	})
	if err != nil {
		return nil, connecterr.Internal(err)
	}
	out := make([]*restaurantv1.Rating, 0, len(rows))
	for _, x := range rows {
		out = append(out, toRating(x))
	}
	return out, nil
}

// ListRatings (OWNER/MANAGER): newest first.
func (s *Service) ListRatings(ctx context.Context, r *restaurantv1.RatingsRangeRequest) ([]*restaurantv1.Rating, error) {
	return s.between(ctx, r)
}

// GetRatingsSummary (OWNER/MANAGER): means (one decimal) and the low ratings (any score <= 2).
func (s *Service) GetRatingsSummary(ctx context.Context, r *restaurantv1.RatingsRangeRequest) (*restaurantv1.RatingsSummary, error) {
	list, err := s.between(ctx, r)
	if err != nil {
		return nil, err
	}
	out := &restaurantv1.RatingsSummary{Count: int32(len(list)), Low: []*restaurantv1.Rating{}}
	if len(list) == 0 {
		return out, nil
	}
	var avg, food, service, speed float64
	for _, x := range list {
		avg += float64(x.Food+x.Service+x.Speed) / 3
		food += float64(x.Food)
		service += float64(x.Service)
		speed += float64(x.Speed)
		if min(x.Food, x.Service, x.Speed) <= 2 {
			out.Low = append(out.Low, x)
		}
	}
	n := float64(len(list))
	mean := func(sum float64) *float64 { v := math.Round(sum/n*10) / 10; return &v }
	out.Avg, out.Food, out.Service, out.Speed = mean(avg), mean(food), mean(service), mean(speed)
	return out, nil
}

func toRating(x sqlc.ListRatingsBetweenRow) *restaurantv1.Rating {
	number := x.DisplayNumber
	if number == "" {
		number = shift.DisplayNumber(x.Mode, x.FiscalYear, x.Number)
	}
	lang := restaurantv1.Language_LANGUAGE_EN
	if x.Language == "ne" {
		lang = restaurantv1.Language_LANGUAGE_NE
	}
	return &restaurantv1.Rating{
		Id: x.ID.String(), InvoiceId: x.InvoiceID.String(), InvoiceNumber: number,
		Food: int32(x.Food), Service: int32(x.Service), Speed: int32(x.Speed), Comment: x.Comment, Phone: x.Phone,
		CustomerId: uuidStr(x.CustomerID), Language: lang, Table: x.Place, WaiterName: x.WaiterName,
		CreatedAtUnix: x.CreatedAt.Unix(),
	}
}

func uuidStr(u pgtype.UUID) string {
	if !u.Valid {
		return ""
	}
	return uuid.UUID(u.Bytes).String()
}
