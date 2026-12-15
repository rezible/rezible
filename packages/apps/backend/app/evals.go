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

func ListEvalTargets() ([]evals.Target, error) {
	return evals.AllTargets()
}

// RunEvalOptions selects a target and controls its repetitions, result files and console output.
type RunEvalOptions struct {
	Target  string
	Runs    int
	OutDir  string
	Verbose bool
	Writer  io.Writer
}

func RunEval(ctx context.Context, opts RunEvalOptions) error {
	if opts.Writer == nil {
		opts.Writer = io.Discard
	}
	opts.Runs = max(1, opts.Runs)
	if opts.OutDir == "" {
		opts.OutDir = filepath.Join(".evals", opts.Target+"-"+time.Now().Format("20060102T150405"))
	}

	var profiles []Package
	if !opts.Verbose {
		profiles = append(profiles, consoleLogLevelOverride("warn"))
	}

	var evalFn = runWorkflowDataset
	if evals.HasScenario(opts.Target) {
		profiles = append(profiles, agentEvaluationProfile)
		evalFn = runAgentScenario
	}

	return runApplication(evals.WithProgress(ctx, opts.Writer), func(ctx context.Context, a *Application) error {
		result, runErr := evalFn(ctx, a, opts)
		if runErr != nil || result == nil {
			return fmt.Errorf("run: %w", runErr)
		}
		summary, reportErr := evals.Report(*result, opts.OutDir, opts.Writer)
		if reportErr != nil {
			return reportErr
		}
		if summary.Errors > 0 {
			return fmt.Errorf("%d of %d runs errored", summary.Errors, summary.Runs)
		}
		return nil
	}, profiles...)
}

func runAgentScenario(ctx context.Context, a *Application, opts RunEvalOptions) (*evals.RunResult, error) {
	var result *evals.RunResult
	runErr := a.runLifecycleFunc(ctx, func(ctx context.Context) error {
		return a.With(func(agents *evals.AgentEvalService) error {
			var evalErr error
			result, evalErr = agents.Run(ctx, opts.Target, opts.Runs)
			return evalErr
		})
	})
	return result, runErr
}

func runWorkflowDataset(ctx context.Context, a *Application, opts RunEvalOptions) (*evals.RunResult, error) {
	var result *evals.RunResult
	runErr := a.With(func(targets []evals.WorkflowTarget) error {
		index := slices.IndexFunc(targets, func(t evals.WorkflowTarget) bool {
			return t.Target().Name == opts.Target
		})
		if index < 0 {
			return fmt.Errorf("no evaluation target %q", opts.Target)
		}
		result = new(evals.RunWorkflow(ctx, targets[index], opts.Runs))
		return nil
	})
	return result, runErr
}
