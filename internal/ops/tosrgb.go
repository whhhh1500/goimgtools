package ops

import (
	"image"

	"github.com/whhhh1500/goimgtools/internal/iccprof"
	"github.com/whhhh1500/goimgtools/pipeline"
)

// ToSRGB converts the colours of src from the colour profile t was made
// for to sRGB; transparency is kept. With helpers in the pipeline the rows
// of each strip are shared out, as for Modulate.
func ToSRGB(src pipeline.Source, t *iccprof.Transform) pipeline.Source {
	env := pipeline.EnvOf(src)
	ways := env.Helpers() + 1
	return pipeline.Map(src, func(strip *image.NRGBA) error {
		rows := strip.Rect.Dy()
		parts := max(1, min(ways, rows, rows*strip.Rect.Dx()/(8<<10)))
		row := 4 * strip.Rect.Dx()
		env.Parallel(parts, func(k int) {
			for y := k * rows / parts; y < (k+1)*rows/parts; y++ {
				t.ConvertRow(strip.Pix[y*strip.Stride:][:row])
			}
		})
		return nil
	})
}
