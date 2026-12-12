package app

import (
	"context"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"time"

	rez "github.com/rezible/rezible"
	"github.com/rezible/rezible/internal/db"
	"github.com/rezible/rezible/internal/db/evals"
	"github.com/samber/do/v2"
)

type EvalTarget struct {
	Name        string
	Kind        string
	Description string
}

// agentEvaluationProfile prepares the application for agent evaluation scenarios, on a test database: the
// evaluation integration is available, setup events skip detection, and neither periodic jobs nor the model
// judge run, since the scenario decides what the agent faces.
var agentEvaluationProfile = do.Package(
	testDatabaseProfile,
	noPeriodicJobsProfile,
	agentEvaluationOverrides,
)

// agentEvaluationOverrides are what agent evaluation changes in an application already on a test database.
var agentEvaluationOverrides = do.Package(
	override(func(i do.Injector) (*evals.Integration, error) {
		return evals.NewIntegration(do.MustInvoke[rez.Clock](i), true), nil
	}),
	override(func(i do.Injector) (rez.SituationObservationService, error) {
		return evals.NewSetupObservations(do.MustInvoke[*db.SituationObservationService](i)), nil
	}),
	override(func(i do.Injector) (rez.SituationsConfig, error) {
		situations := do.MustInvoke[rez.Config](i).Situations
		situations.ModelJudge = false
		return situations, nil
	}),
)

func ListEvalTargets() ([]EvalTarget, error) {
	raw, targetsErr := evals.AllTargets()
	if targetsErr != nil {
		return nil, targetsErr
	}
	targets := make([]EvalTarget, len(raw))
	for i, target := range raw {
		targets[i] = EvalTarget{
			Name:        target.Name,
			Kind:        string(target.Kind),
			Description: target.Description,
		}
	}
	return targets, nil
}

func RunEval(ctx context.Context, target string, runs int, outDir string, w io.Writer) error {
	if runs < 1 {
		runs = 1
	}
	if outDir == "" {
		outDir = filepath.Join(".evals", target+"-"+time.Now().Format("20060102T150405"))
	}

	var profiles []Package
	isScenario := evals.HasScenario(target)
	if isScenario {
		profiles = append(profiles, agentEvaluationProfile)
	}
	return runApplication(ctx, func(ctx context.Context, a *Application) error {
		var (
			result *evals.RunResult
			runErr error
		)
		if isScenario {
			result, runErr = runAgentScenario(ctx, a, target, runs)
		} else {
			result, runErr = runWorkflowDataset(ctx, a, target, runs)
		}
		if runErr != nil || result == nil {
			return fmt.Errorf("run: %w", runErr)
		}
		summary, reportErr := evals.Report(*result, outDir, w)
		if reportErr != nil {
			return reportErr
		}
		if summary.Errors > 0 {
			return fmt.Errorf("%d of %d runs errored", summary.Errors, summary.Runs)
		}
		return nil
	}, profiles...)
}

func runAgentScenario(ctx context.Context, a *Application, target string, runs int) (*evals.RunResult, error) {
	var result *evals.RunResult
	runErr := a.runLifecycleFunc(ctx, func(ctx context.Context) error {
		return a.With(func(agents *evals.AgentEvalService) error {
			var evalErr error
			result, evalErr = agents.Run(ctx, target, runs)
			return evalErr
		})
	})
	return result, runErr
}

func runWorkflowDataset(ctx context.Context, a *Application, target string, runs int) (*evals.RunResult, error) {
	var result *evals.RunResult
	runErr := a.With(func(targets []evals.WorkflowTarget) error {
		index := slices.IndexFunc(targets, func(t evals.WorkflowTarget) bool {
			return t.Target().Name == target
		})
		if index < 0 {
			return fmt.Errorf("no evaluation target %q", target)
		}
		result = new(evals.RunWorkflow(ctx, targets[index], runs))
		return nil
	})
	return result, runErr
}
