package opslive

import (
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestOpsLiveStore(t *testing.T) {
	ctx := context.Background()
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer client.Close()
	other := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer other.Close()
	writer, reader := New(client), New(other)
	for i := 0; i < 257; i++ {
		require.NoError(t, writer.Put(ctx, strconv.Itoa(i), []byte("row")))
	}
	rows, rev, err := reader.List(ctx)
	require.NoError(t, err)
	require.Len(t, rows, 256)
	require.Zero(t, rev)
	server.FastForward(60 * time.Second)
	require.NoError(t, writer.Put(ctx, "renew", []byte("last")))
	server.FastForward(31 * time.Second)
	writer.Touch(ctx)
	rows, rev, err = reader.List(ctx)
	require.NoError(t, err)
	require.Equal(t, []string{"last"}, rows)
	require.EqualValues(t, 1, rev)
	require.NoError(t, writer.Remove(ctx, "renew"))
	rows, _, err = reader.List(ctx)
	require.NoError(t, err)
	require.Empty(t, rows)
}
