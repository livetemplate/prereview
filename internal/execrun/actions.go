package execrun

import (
	"context"
	"fmt"
	"io"
)

// Deps is what the stage actions work with. Later stages add the agent, the
// code host and the notifier here.
type Deps struct {
	// Out receives the one line each stage prints for the person at the terminal.
	Out io.Writer
}

// Actions is what each stage does. A stage with no action here stops the run
// with ErrNotBuilt.
func Actions(d Deps) map[Stage]Action {
	return map[Stage]Action{
		StageInput: func(ctx context.Context, r *Run) (Stage, error) {
			if err := EnsureWorktree(ctx, r); err != nil {
				return "", err
			}
			fmt.Fprintf(d.Out, "RUN    %s   worktree %s   branch %s\n", r.ID, r.Worktree, r.Branch)
			return StageGoalDraft, nil
		},
	}
}
