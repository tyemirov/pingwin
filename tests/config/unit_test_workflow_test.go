package tests

import (
	"slices"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

const (
	unitTestWorkflowPath    = ".github/workflows/unit-tests.yml"
	unitTestCommand         = "make test"
	pullRequestEvent        = "pull_request"
	pushEvent               = "push"
	defaultBranch           = "master"
	setupGoAction           = "actions/setup-go@"
	goVersionFileInput      = "go-version-file"
	goModuleFile            = "go.mod"
	readOnlyContentsScope   = "contents"
	readOnlyPermissionValue = "read"
)

type workflowDocument struct {
	On          map[string]workflowTrigger `yaml:"on"`
	Permissions map[string]string          `yaml:"permissions"`
	Jobs        map[string]workflowJob     `yaml:"jobs"`
}

type workflowTrigger struct {
	Branches []string `yaml:"branches"`
}

type workflowJob struct {
	Steps []workflowStep `yaml:"steps"`
}

type workflowStep struct {
	Uses string            `yaml:"uses"`
	Run  string            `yaml:"run"`
	With map[string]string `yaml:"with"`
}

// TestUnitTestWorkflowRunsUnitSuiteForPullRequests keeps GitHub running the full unit suite on every pull request.
func TestUnitTestWorkflowRunsUnitSuiteForPullRequests(t *testing.T) {
	var document workflowDocument
	if unmarshalErr := yaml.Unmarshal(readRepoFile(t, unitTestWorkflowPath), &document); unmarshalErr != nil {
		t.Fatalf("parse %s: %v", unitTestWorkflowPath, unmarshalErr)
	}

	pullRequest, pullRequestExists := document.On[pullRequestEvent]
	if !pullRequestExists {
		t.Fatalf("%s must run on %s", unitTestWorkflowPath, pullRequestEvent)
	}
	if len(pullRequest.Branches) != 0 {
		t.Fatalf("%s must run for pull requests to every base branch, got %v", unitTestWorkflowPath, pullRequest.Branches)
	}
	if push := document.On[pushEvent]; !slices.Equal(push.Branches, []string{defaultBranch}) {
		t.Fatalf("%s must run on pushes to %s, got %v", unitTestWorkflowPath, defaultBranch, push.Branches)
	}
	if document.Permissions[readOnlyContentsScope] != readOnlyPermissionValue || len(document.Permissions) != 1 {
		t.Fatalf("%s must grant only %s: %s, got %v", unitTestWorkflowPath, readOnlyContentsScope, readOnlyPermissionValue, document.Permissions)
	}

	if len(document.Jobs) != 1 {
		t.Fatalf("%s must declare one job, got %d", unitTestWorkflowPath, len(document.Jobs))
	}
	for jobName, job := range document.Jobs {
		var commands []string
		setsUpGoFromModule := false
		for _, step := range job.Steps {
			if step.Run != "" {
				commands = append(commands, step.Run)
			}
			if strings.HasPrefix(step.Uses, setupGoAction) && step.With[goVersionFileInput] == goModuleFile {
				setsUpGoFromModule = true
			}
		}
		if !slices.Equal(commands, []string{unitTestCommand}) {
			t.Fatalf("job %s must run only %q, got %v", jobName, unitTestCommand, commands)
		}
		if !setsUpGoFromModule {
			t.Fatalf("job %s must set up Go from %s", jobName, goModuleFile)
		}
	}
}
