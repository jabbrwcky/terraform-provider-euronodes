package provider

import (
	"context"
	"fmt"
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
	return waitWithin(ctx, c, listTimeout, done)
}

// waitWithin polls until done returns true or the timeout ends. A failed read is tried again,
// because the change that it waits for is already accepted.
func waitWithin(ctx context.Context, c *client.Client, timeout time.Duration, done func(context.Context) (bool, error)) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var last error
	err := c.Poll(ctx, func(ctx context.Context) (bool, error) {
		ok, err := done(ctx)
		if err != nil {
			last = err
			return false, nil //nolint:nilerr // the read is tried again, and the last error is reported
		}
		return ok, nil
	})
	if err != nil && last != nil {
		return fmt.Errorf("%w, last error: %w", err, last)
	}
	return err
}

// deleteTimeout bounds the wait for a deleted VM to leave the list.
var deleteTimeout = 10 * time.Minute

// rebuildStartTimeout bounds the wait for a reinstall to take the VM down.
var rebuildStartTimeout = 2 * time.Minute
