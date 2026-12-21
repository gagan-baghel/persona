package assistantwire

// kbRecordingRoutes are the knowledge base's own routes for a stored recording (the assistant's
// kb_recording_routes.go): they answer with or without the recording module.
var kbRecordingRoutes = []string{
	"DELETE /api/v1/kb/recordings/{id}",
	// Stored photos and shared meeting artifacts, read only (assistant/knowledge/kb_recording_media.go).
	"GET /api/v1/recordings/{id}/photos",
	"GET /api/v1/recordings/{id}/photos/{n}",
	"GET /api/v1/recordings/{id}/artifacts",
	"GET /api/v1/recordings/{id}/artifacts/{n}",
}

// recordingAudioRoutes are all-day audio staging's upload switch and finished-part seal, served by the recording
// module (day_audio_upload.go, meeting_audio.go there).
var recordingAudioRoutes = []string{
	"PUT /api/v1/recordings/day-audio-upload",
	"POST /api/v1/recordings/{id}/audio/complete",
}

func init() {
	Routes = append(Routes, kbRecordingRoutes...)
	Routes = append(Routes, recordingAudioRoutes...)
}
