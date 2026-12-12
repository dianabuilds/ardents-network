package worker

import (
	"context"
	"testing"
)

func TestLifetimeRefusesInvalidInstance(t *testing.T) {
	for _, args := range [][2]string{{"reader", ""}, {"other", "1-2-3"}, {"publisher", "invalid"}, {"reader", "0-0-1"}, {"reader", "0-1-0"}} {
		if ServeLifetime(context.Background(), args[0], args[1]) == nil {
			t.Fatalf("accepted lifetime request %q", args)
		}
	}
}
