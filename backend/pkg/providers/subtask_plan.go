package providers

import (
	"context"
	"fmt"
	"slices"

	"pentagi/pkg/database"
	"pentagi/pkg/tools"
)

type subtaskCreator interface {
	CreateSubtask(ctx context.Context, arg database.CreateSubtaskParams) (database.Subtask, error)
}

// CreatePlannedSubtasks stores a plan so that every subtask follows the ones it
// depends on, translating plan positions into the ids the rows receive.
func CreatePlannedSubtasks(ctx context.Context, db subtaskCreator, taskID int64, plan []tools.SubtaskInfo) error {
	ids := make(map[int64]int64, len(plan))
	for _, idx := range dependencyOrder(plan) {
		info := plan[idx]
		dependsOn := slices.Clone(info.DependsOnIDs)
		for _, position := range info.DependsOn {
			if id, ok := ids[position]; ok && !slices.Contains(dependsOn, id) {
				dependsOn = append(dependsOn, id)
			}
		}

		subtask, err := db.CreateSubtask(ctx, database.CreateSubtaskParams{
			Status:      database.SubtaskStatusCreated,
			TaskID:      taskID,
			Title:       info.Title,
			Description: info.Description,
			DependsOn:   dependsOn,
		})
		if err != nil {
			return fmt.Errorf("failed to create subtask %q for task %d: %w", info.Title, taskID, err)
		}
		ids[int64(idx+1)] = subtask.ID
	}
	return nil
}

// dependencyOrder returns plan indexes in execution order, keeping the planned
// order wherever dependencies allow. Positions outside the plan are ignored,
// and a cycle is broken at its earliest subtask.
func dependencyOrder(plan []tools.SubtaskInfo) []int {
	order := make([]int, 0, len(plan))
	placed := make([]bool, len(plan))
	ready := func(idx int) bool {
		for _, position := range plan[idx].DependsOn {
			if position < 1 || position > int64(len(plan)) || position == int64(idx+1) {
				continue
			}
			if !placed[position-1] {
				return false
			}
		}
		return true
	}

	for len(order) < len(plan) {
		next := -1
		for idx := range plan {
			if placed[idx] {
				continue
			}
			if next == -1 {
				next = idx
			}
			if ready(idx) {
				next = idx
				break
			}
		}
		placed[next] = true
		order = append(order, next)
	}
	return order
}
