package team

// task_definition.go — R4 structured task definition (docs/specs/core-loop.md,
// Core Loop step 2: "Define the task clearly — Goal · Deliverables (and
// required format) · Success criteria").
//
// The definition is the intake contract the owner executes against. It is set
// by the CEO (or the human) via team_task action=define after the R4 intake
// pass: infer what you can from the request + retrievable context, run ONE
// batched human_interview for genuine gaps (including tool/context access →
// AccessNeeded), then define BEFORE staffing the task. It replaces the R2
// spec-document ceremony with structured fields on the task itself.
//
// Wire compatibility: TaskDefinition rides on teamTask under the single
// additive "definition" key (broker_types.go teamTaskWire + Marshal/Unmarshal
// enumerate it). Old persisted state loads with a nil Definition; nothing
// downstream requires it.

import (
	"fmt"
	"regexp"
	"strings"
)

// TaskDeliverable is one concrete artifact the task must produce, with the
// exact format the human expects (e.g. name="competitor brief",
// format="markdown table in the wiki").
type TaskDeliverable struct {
	Name   string `json:"name"`
	Format string `json:"format,omitempty"`
}

// TaskDefinition is the structured intake contract on a task. Goal is the
// only required field; SuccessCriteria map onto the existing machine
// verification gate (task_verification.go) where checkable — the CEO passes
// verification_kind/spec/required alongside the define call for those, the
// broker never parses criteria text into commands.
type TaskDefinition struct {
	Goal            string            `json:"goal"`
	Deliverables    []TaskDeliverable `json:"deliverables,omitempty"`
	SuccessCriteria []string          `json:"success_criteria,omitempty"`
	AccessNeeded    []string          `json:"access_needed,omitempty"`
	// ArtifactPath is the one wiki path this task may write for itself.
	// /wiki/write-task accepts exactly this path from exactly this task's
	// owner, which is how a broker-created task (a review, say) produces its
	// deliverable without a per-write human go-ahead. Empty means the task
	// has no self-authorized write and callers still need a human_request.
	ArtifactPath string `json:"artifact_path,omitempty"`
	// ArtifactPaths is the complete set of wiki paths this task may write.
	// ArtifactPath remains the primary/legacy path; normalizeTaskDefinition
	// deduplicates the union and keeps ArtifactPath pointed at the first entry.
	ArtifactPaths []string `json:"artifact_paths,omitempty"`
	// DefinedAt is the RFC3339 timestamp stamped by the broker when the
	// definition was set/updated (callers cannot forge it).
	DefinedAt string `json:"defined_at,omitempty"`
}

// declaredArtifactScopes returns every wiki path this task may write for itself,
// normalized for comparison and deduplicated. It reads both the legacy singular
// field and the additive multi-path field so old persisted state needs no
// migration. Empty means the task declared no self-authorized write.
func declaredArtifactScopes(task *teamTask) []string {
	if task == nil || task.Definition == nil {
		return nil
	}
	candidates := make([]string, 0, 1+len(task.Definition.ArtifactPaths))
	candidates = append(candidates, task.Definition.ArtifactPath)
	candidates = append(candidates, task.Definition.ArtifactPaths...)
	seen := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		candidate = strings.TrimPrefix(candidate, "./")
		candidate = strings.TrimPrefix(candidate, "/")
		if candidate == "" {
			continue
		}
		duplicate := false
		for _, existing := range seen {
			if SameWikiPath(existing, candidate) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			seen = append(seen, candidate)
		}
	}
	return seen
}

// declaredArtifactScope returns the primary path for legacy callers that still
// reason about one scope. Multi-path logic must use declaredArtifactScopes.
func declaredArtifactScope(task *teamTask) string {
	scopes := declaredArtifactScopes(task)
	if len(scopes) == 0 {
		return ""
	}
	return scopes[0]
}

// taskDeclaresArtifactPath reports whether path is in the task's authorized
// write set, using the same canonical comparison as the write gate.
func taskDeclaresArtifactPath(task *teamTask, path string) bool {
	for _, scope := range declaredArtifactScopes(task) {
		if SameWikiPath(scope, path) {
			return true
		}
	}
	return false
}

// artifactScopesOverlap reports whether two tasks authorize any common path.
func artifactScopesOverlap(a, b *teamTask) bool {
	for _, left := range declaredArtifactScopes(a) {
		for _, right := range declaredArtifactScopes(b) {
			if SameWikiPath(left, right) {
				return true
			}
		}
	}
	return false
}

// missingDeclaredArtifactPath returns the first multi-file scope the task has
// not published yet. Single-path tasks keep the legacy completion behavior;
// multi-path tasks must publish every file they were authorized to deliver.
func missingDeclaredArtifactPath(task *teamTask) string {
	scopes := declaredArtifactScopes(task)
	if len(scopes) < 2 {
		return ""
	}
	for _, scope := range scopes {
		found := SameWikiPath(strings.TrimSpace(task.Artifact), scope)
		if !found {
			for _, published := range task.Artifacts {
				if SameWikiPath(published, scope) {
					found = true
					break
				}
			}
		}
		if !found {
			return scope
		}
	}
	return ""
}

// normalizeTaskDefinition validates and canonicalizes a definition from the
// wire. Goal is required; success-criteria entries must be non-empty.
// DefinedAt is always stamped with the broker's now, never trusted from the
// caller. Returns a fresh struct so the caller-owned input is never aliased
// into broker state.
func normalizeTaskDefinition(in *TaskDefinition, now string) (*TaskDefinition, error) {
	if in == nil {
		return nil, fmt.Errorf("definition required: pass goal (plus deliverables/success_criteria/access_needed)")
	}
	goal := strings.TrimSpace(in.Goal)
	if goal == "" {
		return nil, fmt.Errorf("definition goal is required")
	}
	out := &TaskDefinition{Goal: goal, ArtifactPath: strings.TrimSpace(in.ArtifactPath), DefinedAt: now}
	scopes := make([]string, 0, 1+len(in.ArtifactPaths))
	if out.ArtifactPath != "" {
		if err := validateTaskArtifactScope(out.ArtifactPath); err != nil {
			return nil, err
		}
		scopes = append(scopes, out.ArtifactPath)
	}
	for i, scope := range in.ArtifactPaths {
		scope = strings.TrimSpace(scope)
		if scope == "" {
			return nil, fmt.Errorf("definition artifact_paths[%d] is empty", i)
		}
		if err := validateTaskArtifactScope(scope); err != nil {
			return nil, fmt.Errorf("definition artifact_paths[%d]: %w", i, err)
		}
		duplicate := false
		for _, existing := range scopes {
			if SameWikiPath(existing, scope) {
				duplicate = true
				break
			}
		}
		if !duplicate {
			scopes = append(scopes, scope)
		}
	}
	if len(scopes) > 0 {
		if out.ArtifactPath == "" {
			out.ArtifactPath = scopes[0]
		}
		if len(in.ArtifactPaths) > 0 {
			out.ArtifactPaths = append([]string(nil), scopes...)
		}
	}
	for i, d := range in.Deliverables {
		name := strings.TrimSpace(d.Name)
		if name == "" {
			return nil, fmt.Errorf("definition deliverables[%d].name is empty", i)
		}
		out.Deliverables = append(out.Deliverables, TaskDeliverable{
			Name:   name,
			Format: strings.TrimSpace(d.Format),
		})
	}
	for i, c := range in.SuccessCriteria {
		c = strings.TrimSpace(c)
		if c == "" {
			return nil, fmt.Errorf("definition success_criteria[%d] is empty", i)
		}
		out.SuccessCriteria = append(out.SuccessCriteria, c)
	}
	for _, a := range in.AccessNeeded {
		if a = strings.TrimSpace(a); a != "" {
			out.AccessNeeded = append(out.AccessNeeded, a)
		}
	}
	return out, nil
}

// taskArtifactPathPrefixes are the wiki roots a bot may declare as a task's
// self-authorized write scope. /wiki/write-task accepts exactly the declared
// path from the task owner, so this list is what keeps "the task may publish
// its deliverable" from becoming "the task may rewrite any page". A path
// outside these roots still requires a human_request.
var taskArtifactPathPrefixes = []string{
	"team/accounts/",
	"team/emails/",
	"team/playbooks/",
	"team/research/",
	"team/reviews/",
	"team/tasks/",
}

// validateTaskArtifactScope rejects a declared scope that is not a plain
// markdown path under an allowed team root. Distinct from
// validateTaskArtifactPath in task_completion_hook.go, which only sanity-checks
// a delivered-artifact reference.
func validateTaskArtifactScope(p string) error {
	p = strings.TrimSpace(p)
	if p == "" {
		return nil
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, "\\") || strings.Contains(p, "\\") {
		return fmt.Errorf("definition artifact_path must be a wiki-relative path: %q", p)
	}
	if strings.Contains(p, "..") {
		return fmt.Errorf("definition artifact_path must not contain ..: %q", p)
	}
	if !strings.HasSuffix(strings.ToLower(p), ".md") {
		return fmt.Errorf("definition artifact_path must be a .md file: %q", p)
	}
	for _, prefix := range taskArtifactPathPrefixes {
		if strings.HasPrefix(p, prefix) && len(p) > len(prefix) {
			return nil
		}
	}
	return fmt.Errorf("definition artifact_path must live under one of %s; got %q (a bot cannot self-authorize a write elsewhere — ask the human)", strings.Join(taskArtifactPathPrefixes, ", "), p)
}

// definitionPlaceholderRegex matches bracketed-uppercase placeholders an
// bot left in a definition field instead of asking — "[CONTACT NAME]",
// "[NEEDS CONFIRMATION: ARR]", "[TBD]". Requiring an ALL-CAPS opener keeps
// ordinary markdown links ("[Q4 brief](…)") out of the match.
var definitionPlaceholderRegex = regexp.MustCompile(`\[[A-Z][A-Z0-9 _:,'%$.-]*`)

// definitionGapMarkers reports the placeholder/gap markers present in a
// definition's text fields — the deterministic E5 intake gate (ten-out-of-ten:
// v3's CEO wrote around "[CONTACT NAME]" holes without interviewing). A gap is
// a bracketed-uppercase placeholder, a "NEEDS CONFIRMATION" flag, or a "TBD"
// token in goal / deliverables / success criteria. Returned strings name the
// offending fields so the raised interview can quote them.
func definitionGapMarkers(def *TaskDefinition) []string {
	if def == nil {
		return nil
	}
	var gaps []string
	check := func(field, text string) {
		if hasDefinitionPlaceholder(text) {
			gaps = append(gaps, fmt.Sprintf("%s: %q", field, strings.TrimSpace(text)))
		}
	}
	check("goal", def.Goal)
	for _, d := range def.Deliverables {
		check("deliverable", d.Name)
		check("deliverable format", d.Format)
	}
	for _, c := range def.SuccessCriteria {
		check("success criterion", c)
	}
	return gaps
}

// hasDefinitionPlaceholder reports whether one definition field carries a
// placeholder/gap marker.
func hasDefinitionPlaceholder(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	upper := strings.ToUpper(text)
	if strings.Contains(upper, "NEEDS CONFIRMATION") {
		return true
	}
	// "TBD" as a standalone word (not a substring of e.g. "outbound").
	for _, tok := range strings.FieldsFunc(upper, func(r rune) bool {
		return !(r >= 'A' && r <= 'Z') && !(r >= '0' && r <= '9')
	}) {
		if tok == "TBD" {
			return true
		}
	}
	return definitionPlaceholderRegex.MatchString(text)
}

// taskDefinitionPacketLines renders the definition for work packets
// (notification_context.go). The caller prepends its own header line; these
// lines are indented to sit under it. Nil/empty definitions render nothing.
func taskDefinitionPacketLines(def *TaskDefinition) []string {
	if def == nil || strings.TrimSpace(def.Goal) == "" {
		return nil
	}
	// Clip each rendered field like Details is clipped — definition text is
	// the same trust/size class (review note: avoid unbounded packet bloat).
	lines := []string{"  Goal: " + truncate(strings.TrimSpace(def.Goal), 1000)}
	if len(def.Deliverables) > 0 {
		parts := make([]string, 0, len(def.Deliverables))
		for _, d := range def.Deliverables {
			if strings.TrimSpace(d.Format) != "" {
				parts = append(parts, fmt.Sprintf("%s (format: %s)", d.Name, d.Format))
			} else {
				parts = append(parts, d.Name)
			}
		}
		lines = append(lines, "  Deliverables: "+truncate(strings.Join(parts, "; "), 1000))
	}
	if len(def.SuccessCriteria) > 0 {
		lines = append(lines, "  Success criteria:")
		for i, c := range def.SuccessCriteria {
			lines = append(lines, fmt.Sprintf("    %d. %s", i+1, truncate(c, 600)))
		}
	}
	if len(def.AccessNeeded) > 0 {
		lines = append(lines, "  Access needed: "+truncate(strings.Join(def.AccessNeeded, "; "), 600))
	}
	if scopes := declaredArtifactScopes(&teamTask{Definition: def}); len(scopes) > 0 {
		lines = append(lines, "  Write scope(s): "+truncate(strings.Join(scopes, "; "), 1000))
	}
	return lines
}
