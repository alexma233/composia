package controller

import (
	"slices"
	"testing"
	"testing/synctest"
)

func TestContainerAdmissionIsFIFOOnlyForTheSameTarget(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var queue containerAdmission
		leave := queue.enter("node", "container")
		var order []int
		for i := range 3 {
			go func() {
				release := queue.enter("node", "container")
				defer release()
				order = append(order, i)
			}()
			synctest.Wait()
		}
		queue.enter("other-node", "container")()
		queue.enter("node", "other-container")()
		if len(order) != 0 {
			t.Fatal("a later request passed the first request")
		}
		leave()
		synctest.Wait()
		if !slices.Equal(order, []int{0, 1, 2}) || len(queue.tails) != 0 {
			t.Fatalf("admission order %v, remaining queues %d", order, len(queue.tails))
		}
	})
}
