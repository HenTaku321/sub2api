// Package opslive stores bounded, ephemeral admin error summaries across instances.
package opslive

import (
	"context"
	"time"

	"github.com/redis/go-redis/v9"
)

type Store struct{ client *redis.Client }

func New(client *redis.Client) *Store { return &Store{client} }

const index = "ops:{attempts}:active"
const prefix = "ops:{attempts}:row:"
const revision = "ops:{attempts}:revision"

// The same hash slot keeps eviction and refresh atomic. A crashed process
// cannot leave either an unbounded index or orphaned snapshots behind.
var put = redis.NewScript(`
redis.call('SET',KEYS[2],ARGV[1],'EX',90)
redis.call('ZADD',KEYS[1],ARGV[2],KEYS[2])
redis.call('EXPIRE',KEYS[1],90)
local excess=redis.call('ZRANGE',KEYS[1],0,-257)
for _,key in ipairs(excess) do redis.call('DEL',key);redis.call('ZREM',KEYS[1],key) end
return 1`)

func (s *Store) Put(ctx context.Context, id string, data []byte) error {
	return put.Run(ctx, s.client, []string{index, prefix + id}, data, time.Now().UnixMilli()).Err()
}
func (s *Store) Remove(ctx context.Context, id string) error {
	_, err := s.client.TxPipelined(ctx, func(p redis.Pipeliner) error { p.Del(ctx, prefix+id); p.ZRem(ctx, index, prefix+id); return nil })
	return err
}
func (s *Store) Touch(ctx context.Context) { s.client.Incr(ctx, revision) }
func (s *Store) List(ctx context.Context) ([]string, int64, error) {
	p := s.client.Pipeline()
	ids := p.ZRevRange(ctx, index, 0, 255)
	rev := p.Get(ctx, revision)
	if _, err := p.Exec(ctx); err != nil && err != redis.Nil {
		return nil, 0, err
	}
	v, _ := rev.Int64()
	out := []string{}
	if len(ids.Val()) == 0 {
		return out, v, nil
	}
	rows, err := s.client.MGet(ctx, ids.Val()...).Result()
	if err != nil {
		return nil, 0, err
	}
	for _, r := range rows {
		if str, ok := r.(string); ok {
			out = append(out, str)
		}
	}
	return out, v, nil
}
