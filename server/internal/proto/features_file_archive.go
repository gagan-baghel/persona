package proto

// FeatureFileArchive announces read-only archive directory listing and single-entry streaming
// (GET /api/v1/machines/{mid}/file/archive and GET /api/v1/machines/{mid}/file/archive/entry).
const FeatureFileArchive = "file_archive"

func init() { Features = append(Features, FeatureFileArchive) }
