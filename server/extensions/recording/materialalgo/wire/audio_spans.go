package wire

// AudioChunk is one PCM16 chunk file: N samples from sample From. It is the
// neutral shape of the writers' index.json chunks (the "from"/"samples" tags
// keep that file's on-disk contract) and the input of the pure audio-span
// rules. Samples are whole PCM16 samples; bytes are two per sample and are
// handled by the IO layer, not these rules.
type AudioChunk struct {
	From int64 `json:"from"`
	N    int64 `json:"samples"`
}
