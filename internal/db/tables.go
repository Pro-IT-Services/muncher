package db

import (
	"context"
	"regexp"
	"strings"
)

// ColType is a column's backend-neutral type, used by backup and restore.
type ColType string

const (
	ColID    ColType = "id"    // UUID: TEXT in SQLite, uuid in PostgreSQL
	ColText  ColType = "text"  // string
	ColInt   ColType = "int"   // int64
	ColFloat ColType = "float" // float64
	ColBool  ColType = "bool"  // bool: 0/1 in SQLite
	ColJSON  ColType = "json"  // JSON text: TEXT in SQLite, jsonb in PostgreSQL
)

// Column describes one column. Row values use Go types: string for id, text
// and json; int64; float64; bool; nil for NULL.
type Column struct {
	Name string  `json:"name"`
	Type ColType `json:"type"`
}

// Table describes one table included in backups.
type Table struct {
	Name    string
	Columns []Column
	OrderBy string // stable order for export
}

// BackupTables lists every table a backup contains, in an order that
// satisfies foreign keys on restore. A conformance test checks this list
// against the real schema, so a migration that adds a table or column fails
// tests until it is described here.
var BackupTables = []Table{
	{Name: "settings", OrderBy: "key", Columns: []Column{
		{"key", ColText}, {"value", ColJSON}, {"updated_at", ColInt},
	}},
	{Name: "users", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"username", ColText}, {"username_norm", ColText}, {"display_name", ColText},
		{"password_hash", ColText}, {"role", ColText}, {"is_disabled", ColBool},
		{"max_content_rating", ColText}, {"prefs", ColJSON}, {"created_at", ColInt}, {"last_login_at", ColInt},
		{"all_libraries", ColBool}, {"max_age", ColInt}, {"block_unrated", ColBool}, {"language", ColText}, {"max_quality_home", ColText}, {"max_quality_away", ColText},
	}},
	{Name: "devices", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"client_device_id", ColText}, {"name", ColText},
		{"client", ColText}, {"client_version", ColText}, {"platform", ColText},
		{"created_at", ColInt}, {"last_seen_at", ColInt}, {"last_ip", ColText},
	}},
	{Name: "auth_tokens", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"device_id", ColID}, {"kind", ColText}, {"name", ColText},
		{"token_hash", ColText}, {"scopes", ColJSON}, {"created_at", ColInt}, {"last_used_at", ColInt},
		{"expires_at", ColInt}, {"revoked_at", ColInt},
	}},
	{Name: "activity_log", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"at", ColInt}, {"user_id", ColID}, {"severity", ColText}, {"kind", ColText},
		{"message", ColText}, {"data", ColJSON},
	}},
	{Name: "scheduled_tasks", OrderBy: "key", Columns: []Column{
		{"key", ColText}, {"interval_ms", ColInt}, {"enabled", ColBool}, {"next_run_at", ColInt},
		{"last_run_at", ColInt},
	}},
	{Name: "libraries", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"name", ColText}, {"kind", ColText}, {"write_mode", ColText}, {"settings", ColJSON},
		{"sort_order", ColInt}, {"created_at", ColInt}, {"updated_at", ColInt}, {"last_scan_at", ColInt},
	}},
	{Name: "library_paths", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"library_id", ColID}, {"path", ColText},
	}},
	// items reference each other (parent_id, show_id); restores defer the
	// foreign-key checks to the end of the transaction.
	{Name: "items", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"library_id", ColID}, {"kind", ColText}, {"parent_id", ColID}, {"show_id", ColID},
		{"group_key", ColText}, {"title", ColText}, {"sort_title", ColText}, {"original_title", ColText},
		{"index_number", ColInt}, {"index_number_end", ColInt}, {"parent_index_number", ColInt}, {"year", ColInt},
		{"premiere_date", ColText}, {"runtime_ms", ColInt}, {"overview", ColText}, {"extra", ColJSON},
		{"locked_fields", ColJSON}, {"match_state", ColText}, {"available", ColBool}, {"added_at", ColInt},
		{"updated_at", ColInt}, {"tagline", ColText}, {"content_rating", ColText}, {"community_rating", ColFloat},
		{"status", ColText}, {"original_language", ColText}, {"metadata_refreshed_at", ColInt},
		{"search_text", ColText}, {"content_age", ColInt},
	}},
	{Name: "media_versions", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"item_id", ColID}, {"version_key", ColText}, {"edition", ColText}, {"label", ColText},
		{"container", ColText}, {"duration_ms", ColInt}, {"bitrate", ColInt}, {"width", ColInt}, {"height", ColInt},
		{"video_codec", ColText}, {"audio_codec", ColText}, {"hdr_format", ColText}, {"created_at", ColInt},
	}},
	{Name: "media_files", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"version_id", ColID}, {"library_id", ColID}, {"part_index", ColInt}, {"path", ColText},
		{"size", ColInt}, {"mtime", ColInt}, {"content_hash", ColText}, {"container", ColText},
		{"duration_ms", ColInt}, {"bitrate", ColInt}, {"probe", ColJSON}, {"probe_error", ColText},
		{"probed_at", ColInt}, {"missing_since", ColInt}, {"created_at", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "media_streams", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"file_id", ColID}, {"stream_index", ColInt}, {"kind", ColText}, {"codec", ColText},
		{"profile", ColText}, {"level", ColInt}, {"language", ColText}, {"title", ColText}, {"is_default", ColBool},
		{"is_forced", ColBool}, {"is_external", ColBool}, {"external_path", ColText}, {"width", ColInt},
		{"height", ColInt}, {"frame_rate", ColFloat}, {"pix_fmt", ColText}, {"bit_depth", ColInt},
		{"color_transfer", ColText}, {"color_primaries", ColText}, {"hdr_format", ColText}, {"dv_profile", ColInt},
		{"channels", ColInt}, {"channel_layout", ColText}, {"sample_rate", ColInt}, {"bitrate", ColInt},
	}},
	{Name: "chapters", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"file_id", ColID}, {"idx", ColInt}, {"start_ms", ColInt}, {"end_ms", ColInt},
		{"title", ColText},
	}},
	{Name: "user_item_data", OrderBy: "user_id, item_id", Columns: []Column{
		{"user_id", ColID}, {"item_id", ColID}, {"played", ColBool}, {"play_count", ColInt},
		{"position_ms", ColInt}, {"last_played_at", ColInt}, {"is_favorite", ColBool}, {"updated_at", ColInt},
		{"locator", ColText},
	}},
	// Metadata. Ordered so that PostgreSQL's immediate foreign-key checks
	// pass: people, tags and collections before the tables that link to them.
	{Name: "people", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"name", ColText}, {"name_norm", ColText}, {"tmdb_id", ColText}, {"imdb_id", ColText},
		{"birthday", ColText}, {"biography", ColText}, {"created_at", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "tags", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"kind", ColText}, {"name", ColText}, {"name_norm", ColText},
	}},
	{Name: "collections", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"library_id", ColID}, {"title", ColText}, {"sort_title", ColText}, {"overview", ColText},
		{"tmdb_id", ColText}, {"created_at", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "item_external_ids", OrderBy: "item_id, provider", Columns: []Column{
		{"item_id", ColID}, {"provider", ColText}, {"external_id", ColText},
	}},
	{Name: "item_people", OrderBy: "item_id, person_id, role", Columns: []Column{
		{"item_id", ColID}, {"person_id", ColID}, {"role", ColText}, {"character", ColText}, {"sort_order", ColInt},
	}},
	{Name: "item_tags", OrderBy: "item_id, tag_id", Columns: []Column{
		{"item_id", ColID}, {"tag_id", ColID},
	}},
	{Name: "collection_items", OrderBy: "collection_id, item_id", Columns: []Column{
		{"collection_id", ColID}, {"item_id", ColID},
	}},
	{Name: "images", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"item_id", ColID}, {"person_id", ColID}, {"collection_id", ColID}, {"kind", ColText},
		{"source", ColText}, {"url", ColText}, {"path", ColText}, {"provider", ColText}, {"language", ColText},
		{"width", ColInt}, {"height", ColInt}, {"is_selected", ColBool}, {"sort_order", ColInt}, {"created_at", ColInt},
	}},
	{Name: "user_libraries", OrderBy: "user_id,library_id", Columns: []Column{
		{"user_id", ColID}, {"library_id", ColID},
	}},
	{Name: "user_totp", OrderBy: "user_id", Columns: []Column{
		{"user_id", ColID}, {"secret", ColText}, {"pending", ColText}, {"enabled", ColBool},
		{"last_step", ColInt}, {"recovery", ColText}, {"updated_at", ColInt},
	}},
	{Name: "oidc_providers", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"name", ColText}, {"issuer", ColText}, {"client_id", ColText}, {"secret_enc", ColText},
		{"scopes", ColText}, {"auth_url", ColText}, {"token_url", ColText}, {"jwks_url", ColText},
		{"algorithms", ColJSON}, {"enabled", ColBool}, {"allow_create", ColBool}, {"allow_admin", ColBool},
		{"enforces_2fa", ColBool}, {"mfa_acr", ColText}, {"mapping", ColJSON}, {"created_at", ColInt},
		{"updated_at", ColInt},
	}},
	{Name: "user_oidc_identities", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"provider_id", ColID}, {"issuer", ColText}, {"subject", ColText},
		{"label", ColText}, {"created_at", ColInt}, {"last_login_at", ColInt},
	}},
	{Name: "app_passwords", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"name", ColText}, {"scope", ColText}, {"password_hash", ColText},
		{"kosync_hash", ColText}, {"created_at", ColInt}, {"last_used_at", ColInt}, {"last_ip", ColText},
	}},
	{Name: "book_digests", OrderBy: "file_id", Columns: []Column{
		{"file_id", ColID}, {"digest", ColText}, {"size", ColInt}, {"mtime", ColInt},
	}},
	{Name: "kosync_progress", OrderBy: "user_id, document", Columns: []Column{
		{"user_id", ColID}, {"document", ColText}, {"progress", ColText}, {"percentage", ColFloat},
		{"device", ColText}, {"device_id", ColText}, {"locator", ColText}, {"updated_at", ColInt},
	}},
	{Name: "notifications", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"kind", ColText}, {"title", ColText}, {"body", ColText},
		{"link", ColText}, {"created_at", ColInt}, {"read_at", ColInt},
	}},
	{Name: "notify_channels", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"kind", ColText}, {"name", ColText}, {"enabled", ColBool}, {"config", ColText},
		{"secret_enc", ColText}, {"allow_local", ColBool}, {"events", ColText}, {"last_status", ColText},
		{"last_at", ColInt}, {"created_at", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "notify_prefs", OrderBy: "user_id", Columns: []Column{
		{"user_id", ColID}, {"email", ColText}, {"ntfy_topic", ColText}, {"routes", ColText}, {"updated_at", ColInt},
		{"email_verified", ColBool}, {"verify_hash", ColText}, {"verify_expires", ColInt}, {"verify_attempts", ColInt}, {"verify_sent", ColText},
	}},
	{Name: "operation_batches", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"library_id", ColID}, {"kind", ColText}, {"state", ColText}, {"created_by", ColID},
		{"summary", ColJSON}, {"error", ColText}, {"created_at", ColInt}, {"finished_at", ColInt},
	}},
	{Name: "file_operations", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"batch_id", ColID}, {"seq", ColInt}, {"op", ColText}, {"src", ColText}, {"dst", ColText},
		{"staged", ColText}, {"backup", ColText}, {"item_id", ColID}, {"state", ColText}, {"error", ColText},
		{"done_at", ColInt},
	}},
	{Name: "markers", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"version_id", ColID}, {"kind", ColText}, {"start_ms", ColInt}, {"end_ms", ColInt},
		{"source", ColText}, {"created_at", ColInt}, {"confidence", ColFloat}, {"detail", ColText},
	}},
	{Name: "segment_analysis", OrderBy: "version_id", Columns: []Column{
		{"version_id", ColID}, {"signature", ColText}, {"partners", ColInt}, {"result", ColText}, {"analysed_at", ColInt},
	}},
	{Name: "play_history", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"item_id", ColID}, {"version_id", ColID}, {"device_id", ColID},
		{"started_at", ColInt}, {"stopped_at", ColInt}, {"start_position_ms", ColInt}, {"end_position_ms", ColInt},
		{"method", ColText}, {"transcode_reasons", ColJSON}, {"backend", ColText}, {"client", ColText}, {"ip", ColText},
	}},
	// Requests and issues.
	{Name: "fulfil_targets", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"kind", ColText}, {"name", ColText}, {"base_url", ColText}, {"secret_enc", ColText},
		{"is_4k", ColBool}, {"is_default", ColBool}, {"enabled", ColBool}, {"options", ColJSON},
		{"created_at", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "requests", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"requested_by", ColID}, {"media_type", ColText}, {"tmdb_id", ColInt}, {"tvdb_id", ColInt},
		{"imdb_id", ColText}, {"title", ColText}, {"year", ColInt}, {"poster_path", ColText}, {"is_4k", ColBool},
		{"status", ColText}, {"note", ColText}, {"decided_by", ColID}, {"decided_at", ColInt},
		{"decline_reason", ColText}, {"target_id", ColID}, {"target_options", ColJSON}, {"item_id", ColID},
		{"created_at", ColInt}, {"updated_at", ColInt}, {"available_at", ColInt},
	}},
	{Name: "request_seasons", OrderBy: "request_id, season_number", Columns: []Column{
		{"request_id", ColID}, {"season_number", ColInt}, {"status", ColText},
	}},
	{Name: "request_fulfilments", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"request_id", ColID}, {"target_id", ColID}, {"target_name", ColText},
		{"external_ref", ColText}, {"state", ColText}, {"detail", ColText}, {"last_error", ColText},
		{"created_at", ColInt}, {"last_checked_at", ColInt},
	}},
	{Name: "user_request_rules", OrderBy: "user_id", Columns: []Column{
		{"user_id", ColID}, {"can_request", ColBool}, {"auto_approve", ColBool}, {"can_4k", ColBool},
		{"movie_quota", ColInt}, {"movie_days", ColInt}, {"show_quota", ColInt}, {"show_days", ColInt},
		{"updated_at", ColInt},
	}},
	{Name: "issues", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"item_id", ColID}, {"reported_by", ColID}, {"kind", ColText}, {"body", ColText},
		{"status", ColText}, {"resolved_by", ColID}, {"created_at", ColInt}, {"updated_at", ColInt},
		{"resolved_at", ColInt},
	}},
	{Name: "issue_comments", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"issue_id", ColID}, {"user_id", ColID}, {"body", ColText}, {"created_at", ColInt},
	}},
	{Name: "item_ratings", OrderBy: "item_id, source", Columns: []Column{
		{"item_id", ColID}, {"source", ColText}, {"value", ColFloat}, {"votes", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "photo_info", OrderBy: "item_id", Columns: []Column{
		{"item_id", ColID}, {"taken_at", ColText}, {"width", ColInt}, {"height", ColInt}, {"orientation", ColInt},
		{"format", ColText}, {"camera_make", ColText}, {"camera_model", ColText}, {"lens", ColText},
		{"exposure", ColText}, {"aperture", ColFloat}, {"iso", ColInt}, {"focal_mm", ColFloat},
		{"latitude", ColFloat}, {"longitude", ColFloat}, {"altitude", ColFloat}, {"city", ColText},
		{"region", ColText}, {"country", ColText}, {"country_code", ColText}, {"updated_at", ColInt},
	}},
	{Name: "item_translations", OrderBy: "item_id, language", Columns: []Column{
		{"item_id", ColID}, {"language", ColText}, {"title", ColText}, {"overview", ColText}, {"tagline", ColText},
	}},
	{Name: "tag_translations", OrderBy: "tag_id, language", Columns: []Column{
		{"tag_id", ColID}, {"language", ColText}, {"name", ColText},
	}},
	// Music.
	{Name: "playlists", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"name", ColText}, {"created_at", ColInt}, {"updated_at", ColInt},
		{"rules", ColText},
	}},
	{Name: "playlist_entries", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"playlist_id", ColID}, {"item_id", ColID}, {"position", ColInt}, {"added_at", ColInt},
	}},
	{Name: "file_audio", OrderBy: "file_id", Columns: []Column{
		{"file_id", ColID}, {"track_gain", ColFloat}, {"track_peak", ColFloat}, {"album_gain", ColFloat},
		{"album_peak", ColFloat}, {"delay_samples", ColInt}, {"padding_samples", ColInt}, {"samples", ColInt},
		{"has_lyrics", ColBool}, {"sidecar_lyrics", ColBool}, {"updated_at", ColInt},
	}},
	// Recommendations.
	{Name: "user_item_feedback", OrderBy: "user_id, item_id", Columns: []Column{
		{"user_id", ColID}, {"item_id", ColID}, {"feedback", ColText}, {"created_at", ColInt},
	}},
	// Home and watching.
	{Name: "user_hidden_watching", OrderBy: "user_id, item_id", Columns: []Column{
		{"user_id", ColID}, {"item_id", ColID}, {"hidden_at", ColInt},
	}},
	{Name: "user_ratings", OrderBy: "user_id, item_id", Columns: []Column{
		{"user_id", ColID}, {"item_id", ColID}, {"rating", ColInt}, {"updated_at", ColInt},
	}},
	{Name: "user_watchlist", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"user_id", ColID}, {"kind", ColText}, {"item_id", ColID}, {"tmdb_id", ColInt},
		{"title", ColText}, {"year", ColInt}, {"poster_url", ColText}, {"added_at", ColInt}, {"linked_at", ColInt},
	}},
	// Invite links (codes only as hashes) and per-person rights.
	{Name: "invites", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"code_hash", ColText}, {"created_by", ColID}, {"created_at", ColInt}, {"expires_at", ColInt},
		{"max_uses", ColInt}, {"uses", ColInt}, {"revoked_at", ColInt}, {"note", ColText}, {"role", ColText},
		{"all_libraries", ColBool}, {"max_age", ColInt}, {"block_unrated", ColBool}, {"can_download", ColBool},
		{"can_request", ColBool}, {"require_2fa", ColBool},
	}},
	{Name: "invite_libraries", OrderBy: "invite_id, library_id", Columns: []Column{
		{"invite_id", ColID}, {"library_id", ColID},
	}},
	{Name: "invite_uses", OrderBy: "invite_id, user_id", Columns: []Column{
		{"invite_id", ColID}, {"user_id", ColID}, {"used_at", ColInt},
	}},
	{Name: "user_rights", OrderBy: "user_id", Columns: []Column{
		{"user_id", ColID}, {"can_download", ColBool}, {"require_2fa", ColBool}, {"updated_at", ColInt},
	}},
	// Imports from other media servers (never their API keys).
	{Name: "import_runs", OrderBy: "id", Columns: []Column{
		{"id", ColID}, {"source_kind", ColText}, {"source_key", ColText}, {"label", ColText}, {"settings", ColText},
		{"state", ColText}, {"report", ColText}, {"error", ColText}, {"job_id", ColText}, {"created_by", ColID},
		{"created_at", ColInt}, {"updated_at", ColInt}, {"finished_at", ColInt},
	}},
	{Name: "import_links", OrderBy: "source_key, source_playlist, user_id", Columns: []Column{
		{"source_key", ColText}, {"source_playlist", ColText}, {"user_id", ColID}, {"playlist_id", ColID},
		{"updated_at", ColInt},
	}},
}

// NotBackedUp lists tables deliberately left out of backups.
var NotBackedUp = map[string]string{
	"goose_db_version": "migration bookkeeping; recreated by migrations",
	"jobs":             "transient work queue",
	"library_kinds":    "the kinds a library may have; filled by migrations",
	"item_kinds":       "the kinds an item may have; filled by migrations",
	"trickplay":        "describes thumbnails in the cache; rebuilt by the trickplay task",
	"downloads":        "copies for offline viewing kept in the cache; made again on request",
	// SQLite's full-text index and its internal tables: rebuilt from
	// items.search_text by triggers as items are restored.
	"items_fts":         "search index, rebuilt",
	"items_fts_data":    "search index, rebuilt",
	"items_fts_idx":     "search index, rebuilt",
	"items_fts_content": "search index, rebuilt",
	"items_fts_docsize": "search index, rebuilt",
	"items_fts_config":  "search index, rebuilt",
}

// TableByName finds a backup table description.
func TableByName(name string) (Table, bool) {
	for _, t := range BackupTables {
		if t.Name == name {
			return t, true
		}
	}
	return Table{}, false
}

var identRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// ValidIdent reports whether s is safe to splice into SQL as an identifier.
func ValidIdent(s string) bool { return identRE.MatchString(s) }

// ValidOrderBy reports whether s is a comma-separated list of identifiers.
func ValidOrderBy(s string) bool {
	if s == "" {
		return false
	}
	for _, part := range strings.Split(s, ",") {
		if !ValidIdent(strings.TrimSpace(part)) {
			return false
		}
	}
	return true
}

// TableReader reads tables inside a consistent snapshot.
type TableReader interface {
	// Columns returns the columns to export for t, or ok=false if the table
	// does not exist in this database (an older schema).
	Columns(ctx context.Context, t Table) (cols []Column, ok bool, err error)
	// Rows calls fn for each row, values in cols order.
	Rows(ctx context.Context, t Table, cols []Column, fn func(row []any) error) error
}

// TableWriter inserts rows inside the restore transaction.
type TableWriter interface {
	Insert(ctx context.Context, table string, cols []Column, row []any) error
}

// Backupable is implemented by stores that support backup and restore.
type Backupable interface {
	// SchemaVersion is the applied migration version (0 for an empty database).
	SchemaVersion(ctx context.Context) (int64, error)
	// LatestSchemaVersion is the newest migration this build knows.
	LatestSchemaVersion() (int64, error)
	// MigrateTo applies migrations up to and including version.
	MigrateTo(ctx context.Context, version int64) error
	// Tables lists the tables present.
	Tables(ctx context.Context) ([]string, error)
	// ColumnNames lists a table's columns as the database reports them.
	ColumnNames(ctx context.Context, table string) ([]string, error)
	CountRows(ctx context.Context, table string) (int64, error)
	Snapshot(ctx context.Context, fn func(TableReader) error) error
	Import(ctx context.Context, fn func(TableWriter) error) error
}
