// Command mutgate runs a non-vacuous targeted Go mutation gate over critical
// domain, storage, wire, agentapi, and CLI guards, requiring 100% mutant kill-rate
// across an independently verified CONF-001..004 required inventory.
package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
)

type mutant struct {
	ID      string
	File    string // relative to module root
	Package string // Go package path
	Test    string // exact TestMutKill_* function name
	Find    string // exact single-match anchor
	Replace string // mutated code that MUST still compile cleanly
}

// requiredInventory independently mandates every guard required by CONF-001..004 §3
// so mutgate verifies inventory completeness independently of registry length.
var requiredInventory = []string{
	// CONF-001: model & domain
	"model-allowed-parent-epic",
	"model-allowed-parent-story",
	"model-allowed-parent-task",
	"model-valid-element-id-zero",
	"model-blob-digest-grammar",
	"model-resource-name-whitespace",
	"model-resource-name-traversal",
	"model-link-uri-scheme-smuggling",
	"model-link-uri-dot-segments",
	"model-strict-json-casefold",
	"model-strict-json-utf8",
	"model-exit-code-ok",
	"model-exit-code-internal",
	"model-exit-code-validation",
	"model-exit-code-auth",
	"model-exit-code-conflict",
	"model-manifest-schema-version",
	"model-manifest-required-collections",
	"domain-cycle-rejected",
	"domain-tarjan-multinode",
	"domain-tarjan-self-edge",
	"domain-ancestry-blocked-edge",
	"domain-blocked-predicate",
	"domain-blocked-guard",
	"domain-claim-terminal",
	"domain-claim-blocked",
	"domain-claim-ownership",
	"domain-release-terminal",
	"domain-release-status",
	"domain-release-ownership",
	"domain-list-invalid-filter",
	"domain-list-invalid-status",
	"domain-delete-referenced",
	"domain-active-plan-cancelled",
	"domain-active-plan-done",
	"domain-reopen-done-blocker",
	"domain-import-project-mismatch",
	"domain-snapshot-required-collections",
	"domain-snapshot-sha-mismatch",
	"domain-snapshot-blob-budget",
	// CONF-002: localfs & discovery
	"localfs-cas-conflict",
	"localfs-open-missing-refusal",
	"localfs-init-exists-refusal",
	"localfs-manifest-size-cap",
	"localfs-inroot-symlink",
	"localfs-reused-blob-dir-sync",
	"localfs-commit-root-sync-barrier",
	"localfs-completeness-skips-gc",
	"localfs-gc-canonical-case",
	"localfs-recovery-blobs-sync-barrier",
	"localfs-recovery-sync-barrier",
	"localfs-expected-project-load",
	"localfs-discover-remote",
	"localfs-discover-malformed-config",
	"localfs-discover-invalid-project",
	// CONF-003: remote server, client, & server CLI
	"remote-auth-gate",
	"remote-auth-health-method",
	"remote-info-target-sanitize",
	"remote-nonloopback-token",
	"remote-wire-path-noclean",
	"remote-ifmatch-single-header",
	"remote-ifmatch-strict",
	"remote-maxbytes-413",
	"remote-uint64-details",
	"remote-client-attach-nil-reader",
	"remote-client-attach-unknown-kind",
	"servercli-empty-flag",
	"servercli-positional-refusal",
	"servercli-symlink-project",
	"servercli-project-mismatch",
	// CONF-004: agentapi & CLI
	"agentapi-q-readonly",
	"agentapi-m-writeonly",
	"agentapi-destructive-confirm",
	"agentapi-reserved-dryrun",
	"agentapi-dup-key-refusal",
	"agentapi-batch-cas-advance",
	"agentapi-m-compact-receipt",
	"agentapi-create-checks-bracket",
	"agentapi-grep-file-cap",
	"agentapi-grep-total-cap",
	"agentapi-grep-binary-skip",
	"cli-triple-dash",
	"cli-double-dash-literal",
	"cli-empty-store",
	"cli-empty-dir-refusal",
	"cli-empty-note-refusal",
	"cli-claim-empty-note",
	"cli-release-empty-note",
	"cli-ifmatch-strict",
	"cli-update-bare",
	"cli-plan-exclusive",
	"cli-version-flag-conflict",
	"cli-info-revision-json-conflict",
}

var registry = []mutant{
	// --- internal/model (14) ---
	{
		ID:      "model-allowed-parent-epic",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_AllowedParentEpic",
		Find:    "case TypeEpic:\n\t\treturn false",
		Replace: "case TypeEpic:\n\t\treturn true",
	},
	{
		ID:      "model-allowed-parent-story",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_AllowedParentStory",
		Find:    "case TypeStory:\n\t\treturn parentType == TypeEpic",
		Replace: "case TypeStory:\n\t\treturn true",
	},
	{
		ID:      "model-allowed-parent-task",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_AllowedParentTask",
		Find:    "case TypeTask, TypeBug:\n\t\treturn parentType == TypeStory || parentType == TypeEpic",
		Replace: "case TypeTask, TypeBug:\n\t\treturn true",
	},
	{
		ID:      "model-valid-element-id-zero",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ValidElementIDZero",
		Find:    "return err == nil && n >= 1 && n <= 99999999",
		Replace: "return err == nil && n <= 99999999",
	},
	{
		ID:      "model-blob-digest-grammar",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_BlobDigestGrammar",
		Find:    "sha256RE    = regexp.MustCompile(`^[0-9a-f]{64}$`)",
		Replace: "sha256RE    = regexp.MustCompile(`^[0-9a-fA-F]{1,64}$`)",
	},
	{
		ID:      "model-resource-name-whitespace",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ResourceNameWhitespace",
		Find:    "if strings.TrimSpace(name) != name {",
		Replace: "if false && strings.TrimSpace(name) != name {",
	},
	{
		ID:      "model-resource-name-traversal",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ResourceNameTraversal",
		Find:    "if seg == \"\" || seg == \".\" || seg == \"..\" {\n\t\t\treturn NewError(CodeInvalidResource, \"resource name must not contain empty or dot path segments\")",
		Replace: "if false && (seg == \"\" || seg == \".\" || seg == \"..\") {\n\t\t\treturn NewError(CodeInvalidResource, \"resource name must not contain empty or dot path segments\")",
	},
	{
		ID:      "model-link-uri-scheme-smuggling",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_LinkURISchemeSmuggling",
		Find:    `if strings.Contains(parts[0], ":") {`,
		Replace: `if false && strings.Contains(parts[0], ":") {`,
	},
	{
		ID:      "model-link-uri-dot-segments",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_LinkURIDotSegments",
		Find:    "if seg == \"\" || seg == \".\" || seg == \"..\" {\n\t\t\treturn NewError(CodeInvalidResource, \"relative link must not contain empty or dot path segments\")",
		Replace: "if false && (seg == \"\" || seg == \".\" || seg == \"..\") {\n\t\t\treturn NewError(CodeInvalidResource, \"relative link must not contain empty or dot path segments\")",
	},
	{
		ID:      "model-strict-json-casefold",
		File:    "internal/model/jsonstrict.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_StrictJSONCaseFold",
		Find:    "if !isCanonicalStructKey(key) {",
		Replace: "if false && !isCanonicalStructKey(key) {",
	},
	{
		ID:      "model-strict-json-utf8",
		File:    "internal/model/jsonstrict.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_StrictJSONUTF8",
		Find:    "if !utf8.Valid(data) {",
		Replace: "if false && !utf8.Valid(data) {",
	},
	{
		ID:      "model-exit-code-ok",
		File:    "internal/model/errors.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ExitCodeOK",
		Find:    "if err == nil {\n\t\treturn 0\n\t}",
		Replace: "if err == nil {\n\t\treturn 1\n\t}",
	},
	{
		ID:      "model-exit-code-internal",
		File:    "internal/model/errors.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ExitCodeInternal",
		Find:    "\tdefault:\n\t\treturn 1\n\t}\n}",
		Replace: "\tdefault:\n\t\treturn 2\n\t}\n}",
	},
	{
		ID:      "model-exit-code-validation",
		File:    "internal/model/errors.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ExitCodeValidation",
		Find:    "case CodeInvalidRequest, CodeInvalidParent, CodeInvalidResource:\n\t\treturn 2",
		Replace: "case CodeInvalidRequest, CodeInvalidParent, CodeInvalidResource:\n\t\treturn 1",
	},
	{
		ID:      "model-exit-code-auth",
		File:    "internal/model/errors.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ExitCodeAuth",
		Find:    "case CodeUnauthorized, CodeForbidden:\n\t\treturn 3",
		Replace: "case CodeUnauthorized, CodeForbidden:\n\t\treturn 1",
	},
	{
		ID:      "model-exit-code-conflict",
		File:    "internal/model/errors.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ExitCodeConflict",
		Find:    "case CodeNotFound, CodeAlreadyExists, CodeAlreadyClaimed, CodeBlocked, CodeDependencyCycle, CodeDependencyConflict, CodeRevisionConflict:\n\t\treturn 4",
		Replace: "case CodeNotFound, CodeAlreadyExists, CodeAlreadyClaimed, CodeBlocked, CodeDependencyCycle, CodeDependencyConflict, CodeRevisionConflict:\n\t\treturn 1",
	},
	{
		ID:      "model-manifest-schema-version",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ManifestSchemaVersion",
		Find:    "if s.SchemaVersion != SchemaVersion {",
		Replace: "if false && s.SchemaVersion != SchemaVersion {",
	},
	{
		ID:      "model-manifest-required-collections",
		File:    "internal/model/validate.go",
		Package: "./internal/model",
		Test:    "TestMutKill_Model_ManifestRequiredCollections",
		Find:    "if s.Counters == nil || s.Elements == nil {",
		Replace: "if false && (s.Counters == nil || s.Elements == nil) {",
	},

	// --- internal/domain (20) ---
	{
		ID:      "domain-cycle-rejected",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_CycleRejected",
		Find:    "if cycles := g.cycles(); len(cycles) > 0 {",
		Replace: "if cycles := g.cycles(); false && len(cycles) > 0 {",
	},
	{
		ID:      "domain-tarjan-multinode",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_TarjanMultiNode",
		Find:    "if len(members) > 1 || slices.Contains(g.blockers[id], id) {",
		Replace: "if slices.Contains(g.blockers[id], id) {",
	},
	{
		ID:      "domain-tarjan-self-edge",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_TarjanSelfEdge",
		Find:    "if len(members) > 1 || slices.Contains(g.blockers[id], id) {",
		Replace: "if len(members) > 1 {",
	},
	{
		ID:      "domain-ancestry-blocked-edge",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_AncestryBlockedEdge",
		Find:    "if g.ancestor(id, blocker) || g.ancestor(blocker, id) {",
		Replace: "if false && (g.ancestor(id, blocker) || g.ancestor(blocker, id)) {",
	},
	{
		ID:      "domain-blocked-predicate",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_BlockedPredicate",
		Find:    "if b := g.nodes[id]; b == nil || b.Status != model.StatusDone {",
		Replace: "if b := g.nodes[id]; false && (b == nil || b.Status != model.StatusDone) {",
	},
	{
		ID:      "domain-blocked-guard",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_BlockedGuard",
		Find:    "if (el.Status == model.StatusInProgress || el.Status == model.StatusReview || el.Status == model.StatusDone) && g.blocked(el) {",
		Replace: "if false && (el.Status == model.StatusInProgress || el.Status == model.StatusReview || el.Status == model.StatusDone) && g.blocked(el) {",
	},
	{
		ID:      "domain-claim-terminal",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ClaimTerminalRefused",
		Find:    `if model.IsTerminal(el.Status) {` + "\n\t\t\t" + `return model.NewError(model.CodeDependencyConflict, "cannot claim a terminal element")`,
		Replace: `if false && model.IsTerminal(el.Status) {` + "\n\t\t\t" + `return model.NewError(model.CodeDependencyConflict, "cannot claim a terminal element")`,
	},
	{
		ID:      "domain-claim-blocked",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ClaimBlockedRefused",
		Find:    "if newGraph(s).blocked(el) {",
		Replace: "if false && newGraph(s).blocked(el) {",
	},
	{
		ID:      "domain-claim-ownership",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ClaimOwnership",
		Find:    "if el.Assignee != \"\" && el.Assignee != in.Assignee {",
		Replace: "if false && el.Assignee != \"\" && el.Assignee != in.Assignee {",
	},
	{
		ID:      "domain-release-terminal",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ReleaseTerminalRefused",
		Find:    `if model.IsTerminal(el.Status) {` + "\n\t\t\t" + `return model.NewError(model.CodeDependencyConflict, "cannot release a terminal element")`,
		Replace: `if false && model.IsTerminal(el.Status) {` + "\n\t\t\t" + `return model.NewError(model.CodeDependencyConflict, "cannot release a terminal element")`,
	},
	{
		ID:      "domain-release-status",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ReleaseStatusRefused",
		Find:    "if targetStatus != model.StatusOpen && targetStatus != model.StatusBlocked {",
		Replace: "if false && targetStatus != model.StatusOpen && targetStatus != model.StatusBlocked {",
	},
	{
		ID:      "domain-release-ownership",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ReleaseOwnership",
		Find:    "if in.Assignee != \"\" && el.Assignee != in.Assignee {",
		Replace: "if false && in.Assignee != \"\" && el.Assignee != in.Assignee {",
	},
	{
		ID:      "domain-list-invalid-filter",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ListInvalidFilter",
		Find:    "if f.Type != \"\" && !model.ValidType(f.Type) {",
		Replace: "if false && f.Type != \"\" && !model.ValidType(f.Type) {",
	},
	{
		ID:      "domain-list-invalid-status",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ListInvalidStatus",
		Find:    "if f.Status != \"\" && !model.ValidStatus(f.Status) {",
		Replace: "if false && f.Status != \"\" && !model.ValidStatus(f.Status) {",
	},
	{
		ID:      "domain-delete-referenced",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_DeleteReferencedRefused",
		Find:    "if len(refs) > 0 {",
		Replace: "if false && len(refs) > 0 {",
	},
	{
		ID:      "domain-active-plan-cancelled",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ActivePlanExcludesCancelled",
		Find:    "if !scope[id] || (opts.Active && model.IsTerminal(el.Status)) {",
		Replace: "if !scope[id] || (opts.Active && el.Status == model.StatusDone) {",
	},
	{
		ID:      "domain-active-plan-done",
		File:    "internal/domain/graph.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ActivePlanExcludesDone",
		Find:    "if !scope[id] || (opts.Active && model.IsTerminal(el.Status)) {",
		Replace: "if !scope[id] || (opts.Active && el.Status == model.StatusCancelled) {",
	},
	{
		ID:      "domain-reopen-done-blocker",
		File:    "internal/domain/engine.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ReopenDoneBlockerRefused",
		Find:    "if oldStatus == model.StatusDone && el.Status != model.StatusDone {",
		Replace: "if false && oldStatus == model.StatusDone && el.Status != model.StatusDone {",
	},
	{
		ID:      "domain-import-project-mismatch",
		File:    "internal/domain/resources.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_ImportProjectMismatch",
		Find:    "if next.Project != s.Project {",
		Replace: "if false && next.Project != s.Project {",
	},
	{
		ID:      "domain-snapshot-required-collections",
		File:    "internal/domain/resources.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_SnapshotRequiredCollections",
		Find:    "if snap.Counters == nil || snap.Elements == nil || snap.Blobs == nil {",
		Replace: "if false && (snap.Counters == nil || snap.Elements == nil || snap.Blobs == nil) {",
	},
	{
		ID:      "domain-snapshot-sha-mismatch",
		File:    "internal/domain/resources.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_SnapshotSHAMismatch",
		Find:    "if r.Size != int64(len(data)) || r.SHA256 != digest(data) {",
		Replace: "if r.Size != int64(len(data)) {",
	},
	{
		ID:      "domain-snapshot-blob-budget",
		File:    "internal/domain/resources.go",
		Package: "./internal/domain",
		Test:    "TestMutKill_Domain_SnapshotBlobBudget",
		Find:    "totalBlobBytes += int64(len(data))\n\t\t\t\tif totalBlobBytes > model.MaxSnapshotBlobsBytes {",
		Replace: "totalBlobBytes += int64(len(data))\n\t\t\t\tif false && totalBlobBytes > model.MaxSnapshotBlobsBytes {",
	},

	// --- internal/localfs (14) ---
	{
		ID:      "localfs-cas-conflict",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_CASConflict",
		Find:    "if expected != nil && *expected != base {",
		Replace: "if false && expected != nil && *expected != base {",
	},
	{
		ID:      "localfs-open-missing-refusal",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_OpenMissingRefusal",
		Find:    "if !create {\n\t\t\treturn model.NewError(model.CodeNotFound, \"board.json missing\")\n\t\t}",
		Replace: "if false && !create {\n\t\t\treturn model.NewError(model.CodeNotFound, \"board.json missing\")\n\t\t}",
	},
	{
		ID:      "localfs-init-exists-refusal",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_InitExistsRefusal",
		Find:    "if !existing {\n\t\t\t\treturn model.NewError(model.CodeAlreadyExists, \"board already exists\")\n\t\t\t}",
		Replace: "if false && !existing {\n\t\t\t\treturn model.NewError(model.CodeAlreadyExists, \"board already exists\")\n\t\t\t}",
	},
	{
		ID:      "localfs-manifest-size-cap",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_ManifestSizeCap",
		Find:    "if len(manifestBytes) > model.MaxJSONBytes {",
		Replace: "if false && len(manifestBytes) > model.MaxJSONBytes {",
	},
	{
		ID:      "localfs-inroot-symlink",
		File:    "internal/localfs/blobs.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_InRootSymlinkRefused",
		Find:    "if !linfo.Mode().IsRegular() {\n\t\treturn nil, nil, model.NewError(errCode, \"unsafe non-regular path: \"+name)\n\t}\n\tf, err := root.OpenFile(name, flags|openNoFollowFlags, 0)\n\tif err != nil {\n\t\tif errors.Is(err, fs.ErrNotExist) {\n\t\t\treturn nil, nil, err\n\t\t}\n\t\treturn nil, nil, model.WrapError(errCode, \"cannot safely open \"+name, err)\n\t}\n\tfinfo, err := f.Stat()\n\tif err != nil {\n\t\t_ = f.Close()\n\t\treturn nil, nil, model.WrapError(errCode, \"cannot stat opened \"+name, err)\n\t}\n\tif !finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo) {",
		Replace: "f, err := root.OpenFile(name, flags, 0)\n\tif err != nil {\n\t\tif errors.Is(err, fs.ErrNotExist) {\n\t\t\treturn nil, nil, err\n\t\t}\n\t\treturn nil, nil, model.WrapError(errCode, \"cannot safely open \"+name, err)\n\t}\n\tfinfo, err := f.Stat()\n\tif err != nil {\n\t\t_ = f.Close()\n\t\treturn nil, nil, model.WrapError(errCode, \"cannot stat opened \"+name, err)\n\t}\n\t_ = linfo\n\tif false && (!finfo.Mode().IsRegular() || !os.SameFile(linfo, finfo)) {",
	},
	{
		ID:      "localfs-reused-blob-dir-sync",
		File:    "internal/localfs/blobs.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_ReusedBlobDirSync",
		Find:    "\tif err := d.syncDir(\"blobs\", blobs); err != nil {\n\t\treturn model.WrapError(model.CodeStorageError, \"sync blobs directory\", err)\n\t}",
		Replace: "\tif len(staged) > 0 {\n\t\tif err := d.syncDir(\"blobs\", blobs); err != nil {\n\t\t\treturn model.WrapError(model.CodeStorageError, \"sync blobs directory\", err)\n\t\t}\n\t}",
	},
	{
		ID:      "localfs-commit-root-sync-barrier",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_CommitRootSyncBarrier",
		Find:    `if err := b.syncDir("commit_root", b.root); err != nil {`,
		Replace: `if err := b.syncDir("commit_root", b.root); false && err != nil {`,
	},
	{
		ID:      "localfs-completeness-skips-gc",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_CompletenessGateSkipsGC",
		Find:    "verifiedRefs, blobEntries, err := b.verifyCompleteness(context.Background(), &s)\n\t\tif err != nil {",
		Replace: "verifiedRefs, blobEntries, err := b.verifyCompleteness(context.Background(), &s)\n\t\t_ = err\n\t\tif false {",
	},
	{
		ID:      "localfs-gc-canonical-case",
		File:    "internal/localfs/blobs.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_GCCanonicalCase",
		Find:    "if !entrySet[sha] {",
		Replace: "if false && !entrySet[sha] {",
	},
	{
		ID:      "localfs-recovery-blobs-sync-barrier",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_RecoveryBlobsSyncBarrier",
		Find:    `syncErr := b.syncDir("recovery_blobs", blobs)`,
		Replace: `var syncErr error`,
	},
	{
		ID:      "localfs-recovery-sync-barrier",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_RecoveryDirSyncBarrier",
		Find:    `if err := b.syncDir("recovery_root", b.root); err != nil {`,
		Replace: `if err := b.syncDir("recovery_root", b.root); false && err != nil {`,
	},
	{
		ID:      "localfs-expected-project-load",
		File:    "internal/localfs/store.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_ExpectedProjectLoad",
		Find:    `if b.expectedProject != "" && s.Project != b.expectedProject {`,
		Replace: `if false && b.expectedProject != "" && s.Project != b.expectedProject {`,
	},
	{
		ID:      "localfs-discover-remote",
		File:    "internal/localfs/discover.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_DiscoverRemotePreserved",
		Find:    "if isRemoteStore(path) {\n\t\treturn path\n\t}",
		Replace: "if false && isRemoteStore(path) {\n\t\treturn path\n\t}",
	},
	{
		ID:      "localfs-discover-malformed-config",
		File:    "internal/localfs/discover.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_DiscoverMalformedConfig",
		Find:    "if err := model.DecodeStrictJSONObject(data, &c, nil); err != nil {",
		Replace: "if err := model.DecodeStrictJSONObject(data, &c, nil); false && err != nil {",
	},
	{
		ID:      "localfs-discover-invalid-project",
		File:    "internal/localfs/discover.go",
		Package: "./internal/localfs",
		Test:    "TestMutKill_LocalFS_DiscoverInvalidProject",
		Find:    "if c.Project != \"\" && !model.ValidProjectID(c.Project) {",
		Replace: "if false && c.Project != \"\" && !model.ValidProjectID(c.Project) {",
	},

	// --- internal/remote (10) ---
	{
		ID:      "remote-auth-gate",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_AuthConstantTime",
		Find:    "if !bearer || subtle.ConstantTimeCompare(gotHash[:], s.tokenHash[:]) != 1 {",
		Replace: "if !bearer && subtle.ConstantTimeCompare(gotHash[:], s.tokenHash[:]) != 1 {",
	},
	{
		ID:      "remote-auth-health-method",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_AuthHealthMethod",
		Find:    "func (s *Server) isPublicHealthOrVersion(r *http.Request) bool {\n\tif r.Method != http.MethodGet {\n\t\treturn false\n\t}",
		Replace: "func (s *Server) isPublicHealthOrVersion(r *http.Request) bool {\n\tif false && r.Method != http.MethodGet {\n\t\treturn false\n\t}",
	},
	{
		ID:      "remote-info-target-sanitize",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_InfoTargetSanitize",
		Find:    "info.Mode = \"remote\"\n\t\t\tinfo.Target = \"\"",
		Replace: "info.Mode = \"remote\"",
	},
	{
		ID:      "remote-nonloopback-token",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_NonLoopbackToken",
		Find:    `if opts.Token == "" && !isLoopbackHost(host) {`,
		Replace: `if false && opts.Token == "" && !isLoopbackHost(host) {`,
	},
	{
		ID:      "remote-wire-path-noclean",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_WirePathNoClean",
		Find:    "\t\tif raw == \"\" || raw == \".\" || raw == \"..\" {\n\t\t\treturn nil, model.NewError(errCode, \"empty or dot path segment not allowed\")\n\t\t}\n\t\tval, err := url.PathUnescape(raw)\n\t\tif err != nil {\n\t\t\treturn nil, model.NewError(errCode, \"invalid percent-encoding in path\")\n\t\t}\n\t\tif val == \"\" || val == \".\" || val == \"..\" {",
		Replace: "\t\tval, err := url.PathUnescape(raw)\n\t\tif err != nil {\n\t\t\treturn nil, model.NewError(errCode, \"invalid percent-encoding in path\")\n\t\t}\n\t\tif false && (val == \"\" || val == \".\" || val == \"..\") {",
	},
	{
		ID:      "remote-ifmatch-single-header",
		File:    "internal/remote/protocol.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_IfMatchSingleHeader",
		Find:    "if len(values) == 1 {",
		Replace: "if len(values) >= 1 {",
	},
	{
		ID:      "remote-ifmatch-strict",
		File:    "internal/remote/protocol.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_IfMatchStrict",
		Find:    "if raw != revisionTag(rev) {",
		Replace: "if false && raw != revisionTag(rev) {",
	},
	{
		ID:      "remote-maxbytes-413",
		File:    "internal/remote/server.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_MaxBytesLimit",
		Find:    "reader := http.MaxBytesReader(w, r.Body, limit)",
		Replace: "reader := http.MaxBytesReader(w, r.Body, limit+(1<<20))",
	},
	{
		ID:      "remote-uint64-details",
		File:    "internal/remote/client.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_Uint64Details",
		Find:    "if num, ok := raw.(json.Number); ok {",
		Replace: "if num, ok := raw.(json.Number); false && ok {",
	},
	{
		ID:      "remote-client-attach-nil-reader",
		File:    "internal/remote/client.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_ClientAttachNilReader",
		Find:    "if content == nil {\n\t\t\treturn model.Resource{}, 0, model.NewError(model.CodeInvalidResource, \"file content required\")\n\t\t}",
		Replace: "if content == nil {\n\t\t\tcontent = bytes.NewReader(nil)\n\t\t}",
	},
	{
		ID:      "remote-client-attach-unknown-kind",
		File:    "internal/remote/client.go",
		Package: "./internal/remote",
		Test:    "TestMutKill_Remote_ClientAttachUnknownKind",
		Find:    "default:\n\t\treturn model.Resource{}, 0, model.NewError(model.CodeInvalidResource, \"invalid resource kind\")",
		Replace: "default:\n\t\treturn model.Resource{Name: in.Name, Kind: in.Kind}, 0, nil",
	},

	// --- cmd/agentic-board-server (4) ---
	{
		ID:      "servercli-empty-flag",
		File:    "cmd/agentic-board-server/main.go",
		Package: "./cmd/agentic-board-server",
		Test:    "TestMutKill_ServerCLI_EmptyFlagRefusal",
		Find:    `if name != "token" && trimmed == "" {`,
		Replace: `if false && name != "token" && trimmed == "" {`,
	},
	{
		ID:      "servercli-positional-refusal",
		File:    "cmd/agentic-board-server/main.go",
		Package: "./cmd/agentic-board-server",
		Test:    "TestMutKill_ServerCLI_PositionalRefusal",
		Find:    "if fs.NArg() > 0 {",
		Replace: "if false && fs.NArg() > 0 {",
	},
	{
		ID:      "servercli-symlink-project",
		File:    "cmd/agentic-board-server/main.go",
		Package: "./cmd/agentic-board-server",
		Test:    "TestMutKill_ServerCLI_SymlinkProjectDir",
		Find:    "if !linfo.IsDir() {",
		Replace: "if false && !linfo.IsDir() {",
	},
	{
		ID:      "servercli-project-mismatch",
		File:    "cmd/agentic-board-server/main.go",
		Package: "./cmd/agentic-board-server",
		Test:    "TestMutKill_ServerCLI_ProjectIdentityMismatch",
		Find:    "s, err = localfs.OpenInRoot(ctx, root, p.absData, projectID, projectID, model.CodeStorageError)",
		Replace: "s, err = localfs.OpenInRoot(ctx, root, p.absData, projectID, \"\", model.CodeStorageError)",
	},

	// --- internal/agentapi (9) ---
	{
		ID:      "agentapi-q-readonly",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_QueryReadOnlyWholeBatch",
		Find:    "if e.mutationNames[stmt.Operation] {",
		Replace: "if false && e.mutationNames[stmt.Operation] {",
	},
	{
		ID:      "agentapi-m-writeonly",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_MutateWriteOnlyWholeBatch",
		Find:    "if !e.mutationNames[stmt.Operation] {",
		Replace: "if false && !e.mutationNames[stmt.Operation] {",
	},
	{
		ID:      "agentapi-destructive-confirm",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_DestructiveConfirmGuard",
		Find:    "if !opts.Confirm && !opts.DryRun && e.schema.IsMutationDestructive(stmt.Operation) {",
		Replace: "if false && !opts.Confirm && !opts.DryRun && e.schema.IsMutationDestructive(stmt.Operation) {",
	},
	{
		ID:      "agentapi-reserved-dryrun",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_ReservedDryRunAndDupKeys",
		Find:    `if a.Key == "dry_run" {`,
		Replace: `if false && a.Key == "dry_run" {`,
	},
	{
		ID:      "agentapi-dup-key-refusal",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_DupKeyRefusal",
		Find:    "if seen[a.Key] {",
		Replace: "if false && seen[a.Key] {",
	},
	{
		ID:      "agentapi-batch-cas-advance",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_BatchCASAdvancement",
		Find:    "if !opts.DryRun && currentExpected != nil && e.curMutRev > 0 {",
		Replace: "if false && !opts.DryRun && currentExpected != nil && e.curMutRev > 0 {",
	},
	{
		ID:      "agentapi-m-compact-receipt",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_MutateCompactReceipt",
		Find:    "if opts.Mode == agentquery.LLMReadable {\n\t\tcompact := make([]map[string]any, len(outcomes))",
		Replace: "if false && opts.Mode == agentquery.LLMReadable {\n\t\tcompact := make([]map[string]any, len(outcomes))",
	},
	{
		ID:      "agentapi-create-checks-bracket",
		File:    "internal/agentapi/engine.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_CreateChecksBracketList",
		Find:    "if ch == '[' && precededByNamedEquals(input[:i]) {",
		Replace: "if false && ch == '[' && precededByNamedEquals(input[:i]) {",
	},
	{
		ID:      "agentapi-grep-file-cap",
		File:    "internal/agentapi/grep.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_GrepFileSizeCap",
		Find:    "MaxGrepFileBytes int64 = 256 << 10",
		Replace: "MaxGrepFileBytes int64 = 256 << 20",
	},
	{
		ID:      "agentapi-grep-total-cap",
		File:    "internal/agentapi/grep.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_GrepAggregateCap",
		Find:    "MaxGrepTotalBlobBytes int64 = 4 << 20",
		Replace: "MaxGrepTotalBlobBytes int64 = 4 << 30",
	},
	{
		ID:      "agentapi-grep-binary-skip",
		File:    "internal/agentapi/grep.go",
		Package: "./internal/agentapi",
		Test:    "TestMutKill_AgentAPI_GrepBinaryAndUTF8Skip",
		Find:    "if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {",
		Replace: "if false && (bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw)) {",
	},

	// --- internal/cli (8) ---
	{
		ID:      "cli-triple-dash",
		File:    "internal/cli/flags.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_TripleDashRefusal",
		Find:    "\tcase strings.HasPrefix(key, \"--\") && !strings.HasPrefix(key, \"---\"):\n\t\tname = key[2:]",
		Replace: "\tcase strings.HasPrefix(key, \"--\"):\n\t\tname = strings.TrimLeft(key, \"-\")",
	},
	{
		ID:      "cli-double-dash-literal",
		File:    "internal/cli/flags.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_DoubleDashLiteral",
		Find:    `if !literal && arg == "--" {`,
		Replace: `if false && !literal && arg == "--" {`,
	},
	{
		ID:      "cli-empty-store",
		File:    "internal/cli/cli.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_EmptyStoreFlagRefusal",
		Find:    `if p := s.global.valuePtr("store"); p != nil && strings.TrimSpace(*p) == "" {`,
		Replace: `if p := s.global.valuePtr("store"); false && p != nil && strings.TrimSpace(*p) == "" {`,
	},
	{
		ID:      "cli-empty-dir-refusal",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_EmptyDirRefusal",
		Find:    `if p := f.valuePtr("dir"); p != nil && strings.TrimSpace(*p) == "" {`,
		Replace: `if p := f.valuePtr("dir"); false && p != nil && strings.TrimSpace(*p) == "" {`,
	},
	{
		ID:      "cli-empty-note-refusal",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_EmptyNoteRefusal",
		Find:    "case \"note\":\n\t\tif strings.TrimSpace(s.args[1]) == \"\" {",
		Replace: "case \"note\":\n\t\tif false && strings.TrimSpace(s.args[1]) == \"\" {",
	},
	{
		ID:      "cli-claim-empty-note",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_ClaimEmptyNote",
		Find:    "case \"claim\":\n\t\tif strings.TrimSpace(f.value(\"by\")) == \"\" {\n\t\t\treturn invalid(\"--by is required for claim\")\n\t\t}\n\t\tif note := f.valuePtr(\"note\"); note != nil && strings.TrimSpace(*note) == \"\" {",
		Replace: "case \"claim\":\n\t\tif strings.TrimSpace(f.value(\"by\")) == \"\" {\n\t\t\treturn invalid(\"--by is required for claim\")\n\t\t}\n\t\tif note := f.valuePtr(\"note\"); false && note != nil && strings.TrimSpace(*note) == \"\" {",
	},
	{
		ID:      "cli-release-empty-note",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_ReleaseEmptyNote",
		Find:    "case \"release\":\n\t\tif status := f.valuePtr(\"status\"); status != nil && *status != model.StatusOpen && *status != model.StatusBlocked {\n\t\t\treturn invalid(\"release status must be open or blocked\")\n\t\t}\n\t\tif note := f.valuePtr(\"note\"); note != nil && strings.TrimSpace(*note) == \"\" {",
		Replace: "case \"release\":\n\t\tif status := f.valuePtr(\"status\"); status != nil && *status != model.StatusOpen && *status != model.StatusBlocked {\n\t\t\treturn invalid(\"release status must be open or blocked\")\n\t\t}\n\t\tif note := f.valuePtr(\"note\"); false && note != nil && strings.TrimSpace(*note) == \"\" {",
	},
	{
		ID:      "cli-ifmatch-strict",
		File:    "internal/cli/cli.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_IfMatchStrict",
		Find:    `if !strings.HasPrefix(value, ` + "`\"rev-`" + `) || !strings.HasSuffix(value, ` + "`\"`" + `) {`,
		Replace: `if false && (!strings.HasPrefix(value, ` + "`\"rev-`" + `) || !strings.HasSuffix(value, ` + "`\"`" + `)) {`,
	},
	{
		ID:      "cli-update-bare",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_UpdateBareRefusal",
		Find:    "if !hasUpdate {",
		Replace: "if false && !hasUpdate {",
	},
	{
		ID:      "cli-plan-exclusive",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_PlanPhaseCriticalExclusive",
		Find:    `if f.enabled("critical-path") {`,
		Replace: `if false && f.enabled("critical-path") {`,
	},
	{
		ID:      "cli-version-flag-conflict",
		File:    "internal/cli/cli.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_VersionFlagConflict",
		Find:    `if s.command != "" || len(s.args) > 0 {`,
		Replace: `if false && (s.command != "" || len(s.args) > 0) {`,
	},
	{
		ID:      "cli-info-revision-json-conflict",
		File:    "internal/cli/commands.go",
		Package: "./internal/cli",
		Test:    "TestMutKill_CLI_InfoRevisionJSONConflict",
		Find:    `if f.enabled("revision") && s.output.json {`,
		Replace: `if false && f.enabled("revision") && s.output.json {`,
	},
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "mutgate FAILED: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	seenIDs := make(map[string]bool, len(registry))
	for _, m := range registry {
		if m.ID == "" || m.File == "" || m.Package == "" || m.Test == "" || m.Find == "" {
			return fmt.Errorf("incomplete mutant entry: %+v", m)
		}
		if seenIDs[m.ID] {
			return fmt.Errorf("duplicate mutant ID: %s", m.ID)
		}
		seenIDs[m.ID] = true
	}
	// Independently verify every mandated CONF-001..004 inventory ID is registered.
	for _, reqID := range requiredInventory {
		if !seenIDs[reqID] {
			return fmt.Errorf("missing required CONF inventory mutant ID: %s", reqID)
		}
	}

	modRoot, err := os.Getwd()
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(modRoot, "go.mod")); err != nil {
		return fmt.Errorf("run mutgate from the Go module root (go.mod not found in %s)", modRoot)
	}

	// Pre-validate every mutant anchor matches EXACTLY once in untouched source.
	for _, m := range registry {
		raw, err := os.ReadFile(filepath.Join(modRoot, m.File))
		if err != nil {
			return fmt.Errorf("mutant %s: read %s: %w", m.ID, m.File, err)
		}
		if cnt := strings.Count(string(raw), m.Find); cnt != 1 {
			return fmt.Errorf("mutant %s: anchor in %s matched %d times (must be 1)", m.ID, m.File, cnt)
		}
	}

	repoRoot, err := filepath.Abs(filepath.Join(modRoot, "..", ".."))
	if err != nil {
		return err
	}
	_ = os.Setenv("AGENTIC_BOARD_REPO_ROOT", repoRoot)

	// Stage clean isolated baseline workspace (0700).
	baseDir, err := copyModuleToTemp(modRoot, "ab-mutgate-base-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(baseDir)

	fmt.Printf("mutgate: running clean baseline tests for %d mutants (required inventory %d, isolated workspace per mutant)...\n", len(registry), len(requiredInventory))
	if out, err := runGo(baseDir, 120*time.Second, "test", "-mod=readonly", "-count=1", "./..."); err != nil {
		return fmt.Errorf("clean baseline suite failed: %w\n%s", err, out)
	}
	// Verify every named killer test executes and PASSES in the unmutated baseline!
	pkgTests := make(map[string][]string)
	for _, m := range registry {
		pkgTests[m.Package] = append(pkgTests[m.Package], m.Test)
	}
	for pkg, tests := range pkgTests {
		pattern := "^(" + strings.Join(tests, "|") + ")$"
		out, err := runGo(baseDir, 60*time.Second, "test", "-mod=readonly", "-v", "-count=1", "-run", pattern, pkg)
		if err != nil {
			return fmt.Errorf("baseline killer tests in %s failed: %w\n%s", pkg, err, out)
		}
		for _, testName := range tests {
			if !strings.Contains(out, "--- PASS: "+testName) {
				return fmt.Errorf("baseline killer test %s did not PASS in %s:\n%s", testName, pkg, out)
			}
		}
	}

	// Execute each mutant inside its OWN fresh 0700 isolated temp workspace (zero workspace reuse).
	workers := runtime.NumCPU()
	if workers > 6 {
		workers = 6
	}
	if workers < 1 {
		workers = 1
	}

	type outcome struct {
		m      mutant
		killed bool
		reason string
	}
	jobs := make(chan mutant, len(registry))
	for _, m := range registry {
		jobs <- m
	}
	close(jobs)

	results := make(chan outcome, len(registry))
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for m := range jobs {
				killed, reason := evalMutant(modRoot, m)
				results <- outcome{m: m, killed: killed, reason: reason}
			}
		}()
	}
	wg.Wait()
	close(results)

	killedIDs := make(map[string]bool, len(registry))
	killedCount := 0
	var failures []outcome
	for res := range results {
		if res.killed {
			killedCount++
			killedIDs[res.m.ID] = true
			fmt.Printf("  [KILL] %s (%s -> %s)\n", res.m.ID, res.m.File, res.m.Test)
		} else {
			failures = append(failures, res)
			fmt.Printf("  [SURVIVED/ERR] %s (%s -> %s): %s\n", res.m.ID, res.m.File, res.m.Test, res.reason)
		}
	}

	reqKilled := 0
	for _, reqID := range requiredInventory {
		if killedIDs[reqID] {
			reqKilled++
		}
	}
	total := len(registry)
	pct := float64(killedCount) * 100.0 / float64(total)
	fmt.Printf("mutgate required inventory: %d/%d covered & killed\n", reqKilled, len(requiredInventory))
	fmt.Printf("mutgate summary: %d/%d mutants killed (%.1f%%), %d survived/errored\n", killedCount, total, pct, len(failures))
	if len(failures) > 0 || killedCount != total || reqKilled != len(requiredInventory) {
		return fmt.Errorf("%d mutant(s) survived or errored; 100%% kill-rate required", len(failures))
	}
	return nil
}

func evalMutant(modRoot string, m mutant) (bool, string) {
	workDir, copyErr := copyModuleToTemp(modRoot, "ab-mut-"+m.ID+"-*")
	if copyErr != nil {
		return false, "copy isolated workspace: " + copyErr.Error()
	}
	defer os.RemoveAll(workDir)

	targetPath := filepath.Join(workDir, m.File)
	origBytes, err := os.ReadFile(targetPath)
	if err != nil {
		return false, "read target: " + err.Error()
	}
	orig := string(origBytes)
	if strings.Count(orig, m.Find) != 1 {
		return false, "anchor count != 1"
	}
	mutated := strings.Replace(orig, m.Find, m.Replace, 1)
	if err := os.WriteFile(targetPath, []byte(mutated), 0600); err != nil {
		return false, "write mutant: " + err.Error()
	}

	// 1. Mutant MUST compile cleanly (no vacuous syntax/build errors counted as kills!).
	if compileOut, err := runGo(workDir, 45*time.Second, "test", "-mod=readonly", "-c", "-o", os.DevNull, m.Package); err != nil {
		return false, fmt.Sprintf("mutant failed to compile: %v\n%s", err, compileOut)
	}

	// 2. Run the targeted killer test and require BOTH `--- FAIL: <Test>` AND exact `MUTATION_KILL:<id>` marker.
	testOut, err := runGo(workDir, 45*time.Second, "test", "-mod=readonly", "-v", "-count=1", "-timeout=30s", "-run", "^"+m.Test+"$", m.Package)
	if err == nil {
		return false, "MUTANT SURVIVED (killer test passed)"
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return false, "killer test timed out"
	}
	if strings.Contains(testOut, "--- SKIP: "+m.Test) {
		return false, "killer test was skipped"
	}
	if !strings.Contains(testOut, "--- FAIL: "+m.Test) {
		return false, fmt.Sprintf("missing --- FAIL: %s in output:\n%s", m.Test, testOut)
	}
	marker := "MUTATION_KILL:" + m.ID
	if !strings.Contains(testOut, marker) {
		return false, fmt.Sprintf("missing kill marker %q in output:\n%s", marker, testOut)
	}
	return true, ""
}

func runGo(dir string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf
	err := cmd.Run()
	if ctx.Err() != nil {
		return buf.String(), ctx.Err()
	}
	return buf.String(), err
}

func copyModuleToTemp(srcRoot, prefix string) (string, error) {
	dstRoot, err := os.MkdirTemp("", prefix)
	if err != nil {
		return "", err
	}
	if err := os.Chmod(dstRoot, 0700); err != nil {
		_ = os.RemoveAll(dstRoot)
		return "", err
	}
	err = filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "bin") {
			return filepath.SkipDir
		}
		dst := filepath.Join(dstRoot, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0700)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		return copyFile(path, dst)
	})
	if err != nil {
		_ = os.RemoveAll(dstRoot)
		return "", err
	}
	return dstRoot, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	return errors.Join(copyErr, closeErr)
}
