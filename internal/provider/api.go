package provider

import (
	"context"
	"net/url"
	"time"

	"github.com/jabbrwcky/terraform-provider-euronodes/internal/client"
)

// listTimeout bounds the wait for a background change. Tests shorten it.
var listTimeout = time.Minute

// getOne returns the first row where column equals value, or nil.
func getOne[T any](ctx context.Context, c *client.Client, table, column string, value any) (*T, error) {
	var rows []T
	if err := c.Get(ctx, table, url.Values{column: {client.Eq(value)}}, &rows); err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// waitFor polls until done returns true or listTimeout ends.
func waitFor(ctx context.Context, c *client.Client, done func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	return c.Poll(ctx, done)
}
