package nodeproto

// FileArchive announces file.archive_list and file.archive_entry (read-only archive directory listing
// and bounded single-entry streaming on the computer holding the archive).
const FileArchive = "file_archive"

func init() {
	Announced = append(Announced, FileArchive)
	BulkLane = append(BulkLane, "file.archive_entry")
}
