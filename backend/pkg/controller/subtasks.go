package controller

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"sync"

	"pentagi/pkg/database"
	"pentagi/pkg/providers"
	"pentagi/pkg/tools"

	"github.com/sirupsen/logrus"
)

type SubtaskController interface {
	LoadSubtasks(ctx context.Context, taskID int64, updater TaskUpdater) error
	GenerateSubtasks(ctx context.Context) error
	RefineSubtasks(ctx context.Context) error
	PopSubtask(ctx context.Context, updater TaskUpdater) (SubtaskWorker, error)
	ListSubtasks(ctx context.Context) []SubtaskWorker
	GetSubtask(ctx context.Context, subtaskID int64) (SubtaskWorker, error)
	InvalidateSubtasks(subtaskIDs []int64)
}

type subtaskController struct {
	mx       *sync.Mutex
	taskCtx  *TaskContext
	subtasks map[int64]SubtaskWorker
}

func NewSubtaskController(taskCtx *TaskContext) SubtaskController {
	return &subtaskController{
		mx:       &sync.Mutex{},
		taskCtx:  taskCtx,
		subtasks: make(map[int64]SubtaskWorker),
	}
}

func (stc *subtaskController) LoadSubtasks(ctx context.Context, taskID int64, updater TaskUpdater) error {
	stc.mx.Lock()
	defer stc.mx.Unlock()

	subtasks, err := stc.taskCtx.DB.GetTaskSubtasks(ctx, taskID)
	if err != nil {
		return fmt.Errorf("failed to get subtasks for task %d: %w", taskID, err)
	}

	if len(subtasks) == 0 {
		return fmt.Errorf("no subtasks found for task %d: %w", taskID, ErrNothingToLoad)
	}

	for _, subtask := range subtasks {
		st, err := LoadSubtaskWorker(ctx, subtask, stc.taskCtx, updater)
		if err != nil {
			if errors.Is(err, ErrNothingToLoad) {
				continue
			}

			return fmt.Errorf("failed to create subtask worker: %w", err)
		}

		stc.subtasks[subtask.ID] = st
	}

	return nil
}

func (stc *subtaskController) GenerateSubtasks(ctx context.Context) error {
	plan, err := stc.taskCtx.Provider.GenerateSubtasks(ctx, stc.taskCtx.TaskID)
	if err != nil {
		return fmt.Errorf("failed to generate subtasks for task %d: %w", stc.taskCtx.TaskID, err)
	}

	if len(plan) == 0 {
		if plan == nil {
			return fmt.Errorf("no subtasks generated for task %d", stc.taskCtx.TaskID)
		}

		// An explicit empty generator plan means this task needs no decomposition.
		// Execute the original request as one subtask. A nil plan is not the same
		// thing: it also represents a missing result from a malformed tool call.
		plan = []tools.SubtaskInfo{{
			Title:       stc.taskCtx.TaskTitle,
			Description: stc.taskCtx.TaskInput,
		}}
	}

	// TODO: change it to insert subtasks in transaction
	return providers.CreatePlannedSubtasks(ctx, stc.taskCtx.DB, stc.taskCtx.TaskID, stc.withinCeiling(ctx, plan, 0))
}

func (stc *subtaskController) withinCeiling(ctx context.Context, plan []tools.SubtaskInfo, held int) []tools.SubtaskInfo {
	room := max(providers.TasksNumberLimit-held, 0)
	if len(plan) <= room {
		return plan
	}

	logrus.WithContext(ctx).WithFields(logrus.Fields{
		"flow_id": stc.taskCtx.FlowID,
		"task_id": stc.taskCtx.TaskID,
		"planned": len(plan),
		"held":    held,
		"ceiling": providers.TasksNumberLimit,
	}).Warn("the plan is longer than the subtask ceiling allows, dropping its tail")

	return plan[:room]
}

func (stc *subtaskController) RefineSubtasks(ctx context.Context) error {
	subtasks, err := stc.taskCtx.DB.GetTaskSubtasks(ctx, stc.taskCtx.TaskID)
	if err != nil {
		return fmt.Errorf("failed to get task %d subtasks: %w", stc.taskCtx.TaskID, err)
	}

	plan, err := stc.taskCtx.Provider.RefineSubtasks(ctx, stc.taskCtx.TaskID)
	if err != nil {
		// Refinement is advisory while a previously planned subtask remains.
		// A model refusal must not strand the task, but a database failure,
		// cancellation, or a missing remaining plan still needs its normal error.
		if ctx.Err() == nil && !errors.Is(err, context.Canceled) &&
			(errors.Is(err, providers.ErrAgentModelCall) || errors.Is(err, providers.ErrAgentIterationLimit)) {
			for _, subtask := range subtasks {
				if subtask.Status == database.SubtaskStatusCreated {
					logrus.WithContext(ctx).WithError(err).WithField("task_id", stc.taskCtx.TaskID).
						Warn("subtask refiner failed; continuing the existing plan")
					return nil
				}
			}
		}
		return fmt.Errorf("failed to refine subtasks for task %d: %w", stc.taskCtx.TaskID, err)
	}

	if len(plan) == 0 {
		return nil // no subtasks refined
	}

	subtaskIDs := make([]int64, 0, len(subtasks))
	for _, subtask := range subtasks {
		if subtask.Status == database.SubtaskStatusCreated {
			subtaskIDs = append(subtaskIDs, subtask.ID)
		}
	}

	plan = stc.withinCeiling(ctx, plan, len(subtasks)-len(subtaskIDs))

	err = stc.taskCtx.DB.DeleteSubtasks(ctx, subtaskIDs)
	if err != nil {
		return fmt.Errorf("failed to delete subtasks for task %d: %w", stc.taskCtx.TaskID, err)
	}
	stc.InvalidateSubtasks(subtaskIDs)

	// TODO: change it to insert subtasks in transaction and union it with delete ones
	return providers.CreatePlannedSubtasks(ctx, stc.taskCtx.DB, stc.taskCtx.TaskID, plan)
}

func (stc *subtaskController) PopSubtask(ctx context.Context, updater TaskUpdater) (SubtaskWorker, error) {
	stc.mx.Lock()
	defer stc.mx.Unlock()

	subtasks, err := stc.taskCtx.DB.GetTaskPlannedSubtasks(ctx, stc.taskCtx.TaskID)
	if err != nil {
		return nil, fmt.Errorf("failed to get task planned subtasks: %w", err)
	}

	if len(subtasks) == 0 {
		return nil, nil
	}

	stdb, err := stc.nextSubtask(ctx, subtasks)
	if err != nil {
		return nil, err
	}
	if st, ok := stc.subtasks[stdb.ID]; ok {
		return st, nil
	}

	st, err := NewSubtaskWorker(ctx, stc.taskCtx, stdb.ID, stdb.Title, stdb.Description, updater)
	if err != nil {
		return nil, fmt.Errorf("failed to create subtask worker: %w", err)
	}

	stc.subtasks[stdb.ID] = st

	return st, nil
}

// nextSubtask picks the first planned subtask whose prerequisites finished. One
// behind a failed prerequisite is deferred, not dropped: other work goes first
// and refinement gets a chance to replan it, but if nothing else is left it
// runs anyway, so dependencies can never strand a task.
func (stc *subtaskController) nextSubtask(ctx context.Context, planned []database.Subtask) (database.Subtask, error) {
	hasDependencies := false
	for _, subtask := range planned {
		// A waiting subtask has already started and must be resumed first.
		if subtask.Status == database.SubtaskStatusWaiting {
			return subtask, nil
		}
		hasDependencies = hasDependencies || len(subtask.DependsOn) > 0
	}
	if !hasDependencies {
		return planned[0], nil
	}

	all, err := stc.taskCtx.DB.GetTaskSubtasks(ctx, stc.taskCtx.TaskID)
	if err != nil {
		return database.Subtask{}, fmt.Errorf("failed to get task %d subtasks: %w", stc.taskCtx.TaskID, err)
	}
	unfinished := make(map[int64]bool, len(all))
	for _, subtask := range all {
		unfinished[subtask.ID] = subtask.Status != database.SubtaskStatusFinished
	}

	for _, subtask := range planned {
		if !slices.ContainsFunc(subtask.DependsOn, func(id int64) bool {
			return id != subtask.ID && unfinished[id]
		}) {
			return subtask, nil
		}
	}

	logrus.WithContext(ctx).WithFields(logrus.Fields{
		"task_id":    stc.taskCtx.TaskID,
		"subtask_id": planned[0].ID,
		"depends_on": planned[0].DependsOn,
	}).Warn("every planned subtask has an unfinished prerequisite, running the first one")
	return planned[0], nil
}

func (stc *subtaskController) ListSubtasks(ctx context.Context) []SubtaskWorker {
	stc.mx.Lock()
	defer stc.mx.Unlock()

	subtasks := make([]SubtaskWorker, 0)
	for _, subtask := range stc.subtasks {
		subtasks = append(subtasks, subtask)
	}

	sort.Slice(subtasks, func(i, j int) bool {
		return subtasks[i].GetSubtaskID() < subtasks[j].GetSubtaskID()
	})

	return subtasks
}

func (stc *subtaskController) GetSubtask(ctx context.Context, subtaskID int64) (SubtaskWorker, error) {
	stc.mx.Lock()
	defer stc.mx.Unlock()

	subtask, ok := stc.subtasks[subtaskID]
	if !ok {
		return nil, fmt.Errorf("subtask not found")
	}

	return subtask, nil
}

// InvalidateSubtasks drops workers deleted outside this controller,
// preventing stale cache lookups.
func (stc *subtaskController) InvalidateSubtasks(subtaskIDs []int64) {
	if len(subtaskIDs) == 0 {
		return
	}

	stc.mx.Lock()
	defer stc.mx.Unlock()

	for _, id := range subtaskIDs {
		delete(stc.subtasks, id)
	}
}
