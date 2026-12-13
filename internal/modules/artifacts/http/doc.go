// Package http holds the REST routes of the artifacts module: artifacts of every kind, their
// versions, files and diffs (and, in later changes, folders, reviews, the skill set and the
// baselines). A session or an `sk_` token opens them (identity's RequireSessionOrToken); who may
// see or change what is decided by the use cases behind the root Service, never here.
package http
