package pixels

// FewRows is n, the rows of a strip as pipeline.StripRows gives them, or
// fewer: 64KB of rows, or 16 where that is more, for a strip no work is
// shared out over. A strip stays in the processor's nearer cache then, and
// small images, as overlays are, are not held whole.
func FewRows(n int, rowBytes int64) int {
	return min(n, max(16, int((64<<10)/max(rowBytes, 1))&^15))
}
