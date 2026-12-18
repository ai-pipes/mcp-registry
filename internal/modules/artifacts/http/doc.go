// Package http holds the REST routes of the artifacts module: artifacts of every kind, their
// versions, files and diffs, the review queue, folders, the caller's skill set and the baselines.
// A session or an `sk_` token opens them (identity's RequireSessionOrToken), and the
// administration routes also demand an admin (identity's RequireAdmin) before the body is read.
// Everything else about who may see or change what is decided by the use cases behind the root
// Service; the one thing decided here is that a folder's policy (group names and user ids) is
// shown to admins only.
package http
