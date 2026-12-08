package handler

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"

	"iss-visibility/internal/app/repository"
)

const (
	feedCookieName = "iss_feed_session"
	feedSessionTTL = 24 * time.Hour
)

func (h *Handler) loadFeedSession(ctx *gin.Context) (string, []uint, error) {
	sessionID, _ := ctx.Cookie(feedCookieName)
	var sessionBytes [16]byte
	decoded, err := hex.DecodeString(sessionID)
	newSession := err != nil || len(decoded) != len(sessionBytes)
	if newSession {
		if _, err := rand.Read(sessionBytes[:]); err != nil {
			return "", nil, err
		}
		sessionID = hex.EncodeToString(sessionBytes[:])
	}

	requestContext := ctx.Request.Context()
	ids, err := h.Redis.FeedIDs(requestContext, sessionID)
	if err != nil {
		return "", nil, err
	}
	if len(ids) == 0 {
		ids, err = h.Repository.RandomPublishedObservationPointIDs(requestContext, nil)
		if err != nil {
			return "", nil, err
		}
		if len(ids) > 0 {
			inserted, err := h.Redis.SaveFeedIDs(requestContext, sessionID, ids, feedSessionTTL)
			if err != nil {
				return "", nil, err
			}
			if !inserted {
				ids, err = h.Redis.FeedIDs(requestContext, sessionID)
				if err != nil {
					return "", nil, err
				}
			}
		}
	}

	if newSession {
		ctx.SetSameSite(http.SameSiteLaxMode)
		ctx.SetCookie(feedCookieName, sessionID, int(feedSessionTTL/time.Second), "/api/observation_points",
			"", ctx.Request.TLS != nil, true)
	}
	return sessionID, ids, nil
}

func optionalFeedID(ctx *gin.Context, key string) (uint, bool) {
	query, exists := ctx.GetQuery(key)
	if !exists {
		return 0, true
	}
	id, err := strconv.ParseUint(query, 10, strconv.IntSize)
	if err != nil || id == 0 {
		ctx.Status(http.StatusBadRequest)
		return 0, false
	}
	return uint(id), true
}

func (h *Handler) firstAvailableFeedPoint(userID uint, ids []uint) (repository.ObservationPointWithLikes, error) {
	for _, id := range ids {
		point, err := h.Repository.PublishedObservationPointByID(userID, id)
		if !errors.Is(err, repository.ErrNotFound) {
			return point, err
		}
	}
	return repository.ObservationPointWithLikes{}, repository.ErrNotFound
}

func (h *Handler) nextSessionFeedPoint(
	ctx context.Context,
	sessionID string,
	ids []uint,
	userID, after uint,
) (repository.ObservationPointWithLikes, error) {
	// У точки, открытой из плитки вне набора, «Далее» ведёт к началу ленты.
	start := slices.Index(ids, after) + 1
	point, err := h.firstAvailableFeedPoint(userID, ids[start:])
	if !errors.Is(err, repository.ErrNotFound) || len(ids) == 0 {
		return point, err
	}

	next, err := h.Repository.RandomPublishedObservationPointIDs(ctx, ids)
	if err != nil {
		return point, err
	}
	if len(next) == 0 {
		return point, repository.ErrNotFound
	}
	replaced, err := h.Redis.ReplaceFeedIDs(ctx, sessionID, ids, next)
	if err != nil {
		return point, err
	}
	if !replaced {
		next, err = h.Redis.FeedIDs(ctx, sessionID)
		if err != nil {
			return point, err
		}
	}
	return h.firstAvailableFeedPoint(userID, next)
}
