package db

import (
	"context"
	"testing"
	"time"
)

func TestWithDeadlineOutlivesParentDeadline(t *testing.T) {
	parent, cancelParent := context.WithTimeout(context.Background(), time.Millisecond)
	defer cancelParent()
	ctx, cancel := withDeadline(parent, time.Now().Add(time.Hour))
	defer cancel()

	<-parent.Done()
	time.Sleep(10 * time.Millisecond)
	if err := ctx.Err(); err != nil {
		t.Fatalf("parent's deadline ended the connect context: %v", err)
	}
	if d, _ := ctx.Deadline(); time.Until(d) < 50*time.Minute {
		t.Fatalf("deadline = %v, want about an hour away", d)
	}
}

func TestWithDeadlineFollowsParentCancel(t *testing.T) {
	parent, cancelParent := context.WithCancel(context.Background())
	ctx, cancel := withDeadline(parent, time.Now().Add(time.Hour))
	defer cancel()

	cancelParent()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("cancelling the parent did not cancel the connect context")
	}
}
