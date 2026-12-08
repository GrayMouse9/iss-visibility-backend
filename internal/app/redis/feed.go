package redis

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	goredis "github.com/go-redis/redis/v8"
)

func feedKey(sessionID string) string {
	return servicePrefix + "feed." + sessionID
}

func (c *Client) FeedIDs(ctx context.Context, sessionID string) ([]uint, error) {
	data, err := c.client.Get(ctx, feedKey(sessionID)).Bytes()
	if errors.Is(err, goredis.Nil) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read feed batch: %w", err)
	}

	var ids []uint
	if err := json.Unmarshal(data, &ids); err != nil {
		return nil, fmt.Errorf("decode feed batch: %w", err)
	}
	return ids, nil
}

func (c *Client) SaveFeedIDs(ctx context.Context, sessionID string, ids []uint, ttl time.Duration) (bool, error) {
	data, err := json.Marshal(ids)
	if err != nil {
		return false, fmt.Errorf("encode feed batch: %w", err)
	}

	// Два одновременных запроса с одной cookie сохранят только первый набор.
	inserted, err := c.client.SetNX(ctx, feedKey(sessionID), data, ttl).Result()
	if err != nil {
		return false, fmt.Errorf("save feed batch: %w", err)
	}
	return inserted, nil
}

func (c *Client) ReplaceFeedIDs(ctx context.Context, sessionID string, previous, next []uint) (bool, error) {
	expected, err := json.Marshal(previous)
	if err != nil {
		return false, err
	}
	replacement, err := json.Marshal(next)
	if err != nil {
		return false, err
	}

	key := feedKey(sessionID)
	err = c.client.Watch(ctx, func(tx *goredis.Tx) error {
		stored, err := tx.Get(ctx, key).Bytes()
		if err != nil {
			return err
		}
		if !bytes.Equal(stored, expected) {
			return goredis.TxFailedErr
		}
		_, err = tx.TxPipelined(ctx, func(pipe goredis.Pipeliner) error {
			pipe.Set(ctx, key, replacement, goredis.KeepTTL)
			return nil
		})
		return err
	}, key)
	if errors.Is(err, goredis.TxFailedErr) || errors.Is(err, goredis.Nil) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("replace feed batch: %w", err)
	}
	return true, nil
}
