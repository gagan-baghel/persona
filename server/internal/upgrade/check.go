package upgrade

import (
	"context"
	"errors"
	"slices"

	"github.com/nwverse/persona/server/internal/proto"
)

// Category names the area affected by a check result.
type Category struct{ name string }

func DBCategory() Category        { return Category{"db"} }
func ExtensionCategory() Category { return Category{"extension"} }
func ClientCategory() Category    { return Category{"client"} }
func APIMCPCategory() Category    { return Category{"api_mcp"} }
func ConfigCategory() Category    { return Category{"config"} }
func (c Category) String() string { return c.name }

// Severity says whether a check result prevents the installation or informs its user.
type Severity struct{ name string }

func Blocking() Severity          { return Severity{"blocking"} }
func Warning() Severity           { return Severity{"warning"} }
func Info() Severity              { return Severity{"info"} }
func (s Severity) String() string { return s.name }

// CheckResult describes a finding with a stable machine-readable code, affected objects and a user-facing next step.
type CheckResult struct {
	category Category
	severity Severity
	code     string
	affected []string
	nextStep string
}

func NewCheckResult(category Category, severity Severity, code string, affected []string, nextStep string) CheckResult {
	return CheckResult{category, severity, code, slices.Clone(affected), nextStep}
}

func (r CheckResult) Category() Category { return r.category }
func (r CheckResult) Severity() Severity { return r.severity }
func (r CheckResult) Code() string       { return r.code }
func (r CheckResult) Affected() []string { return slices.Clone(r.affected) }
func (r CheckResult) NextStep() string   { return r.nextStep }

// PublicFinding projects the check with declared logical objects and an action key. The local affected names
// and instructions can contain paths or tool output, so only the explicit public details are used.
func (r CheckResult) PublicFinding(affected []proto.HubUpgradeAffected, next proto.HubUpgradeNextStep) proto.HubUpgradeCheck {
	code := proto.HubUpgradeCode(r.code)
	if !code.Valid() {
		code = proto.HubUpgradeCodeCheckRequired
	}
	if !next.Valid() {
		next = proto.HubUpgradeNextStepReviewUpdate
	}
	return proto.HubUpgradeCheck{
		Category: proto.HubUpgradeCategory(r.category.name), Severity: proto.HubUpgradeSeverity(r.severity.name),
		Code: code, Affected: slices.DeleteFunc(slices.Clone(affected), func(a proto.HubUpgradeAffected) bool { return !a.Valid() }),
		NextStep: next,
	}
}

// Check reads installed or candidate state during preflight. It reports findings as results and uses errors
// for failures to perform the check. Database checks can read via db.ReadMigrationLedger or db.ReadSnapshot.
type Check interface {
	Run(context.Context) ([]CheckResult, error)
}

// CheckFunc adapts a read-only function to Check.
type CheckFunc func(context.Context) ([]CheckResult, error)

func (f CheckFunc) Run(ctx context.Context) ([]CheckResult, error) { return f(ctx) }

// RunChecks runs the explicitly registered checks in registration order.
func (r Registry) RunChecks(ctx context.Context) ([]CheckResult, error) {
	var results []CheckResult
	for _, check := range r.checks {
		found, err := check.Run(ctx)
		if err != nil {
			return nil, err
		}
		for _, result := range found {
			if result.category.name == "" || result.severity.name == "" || result.code == "" || result.nextStep == "" {
				return nil, errors.New("upgrade check result requires a category, severity, code and next step")
			}
		}
		results = append(results, found...)
	}
	return results, nil
}
