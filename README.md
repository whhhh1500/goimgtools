# goimgtools

Image processing for Go that streams. Pictures pass through the chain of operations a few rows at a time and are never decoded whole, so memory stays at a few megabytes whatever the size of the image. A library with a [sharp](https://sharp.pixelplumbing.com/)-like API and a command-line tool, in pure Go, without cgo.

[![Go Reference](https://pkg.go.dev/badge/github.com/whhhh1500/goimgtools.svg)](https://pkg.go.dev/github.com/whhhh1500/goimgtools)
[![test](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml/badge.svg)](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml)

English | [中文](README.zh-CN.md)

## Why goimgtools

Fitting a picture into 1536×1536 on a white background with a watermark, on one thread:

| | goimgtools | Standard library (whole-image decode) |
|---|---|---|
| JPEG 6000×4000 (24 MP), peak process memory | **9.9MB** | 243MB |
| PNG 6900×9200 (63 MP, with alpha), peak process memory | **10.4MB** | 588MB |
| JPEG 6000×4000, time | **0.17s** | 0.85s |
| PNG 6900×9200, time | **1.63s** | 3.10s |

Peak memory includes about 5.4MB used by the Go runtime itself. See [Performance and benchmarks](docs/performance.md) for the setup and the full results.

- **Bounded memory.** 64MB at most by default (`MemoryLimit`). Every buffer that grows with the image counts against the limit; what needs the whole image (rotation, colour reduction, a progressive JPEG from a stream) goes to temporary files beyond its share, and a run that cannot fit returns `ErrMemoryLimit` rather than taking more. Suited to containers and busy image services.
- **The pixels of sharp and Pillow.** JPEG decodes and encodes as libjpeg-turbo does, and resizing, rotation, blur and many other operations give sharp's or Pillow's results to the byte (see [Compatibility](docs/compatibility.md)).
- **Small files.** Encoders built on the methods of mozjpeg, jpegli, libdeflate, Zopfli, oxipng and libwebp, measured against them (see [Compression](#compression)).
- **Many cores, the same output.** `Threads(n)` spreads the work over n cores; the output is byte for byte that of one thread.
- **Safe with files you do not control.** Panics come back as errors, input and output pixel counts are limited, `context` cancellation is honoured, and the library is fuzz-tested continuously.
- **Extensible.** Operations, inputs, file formats and interpolation filters of your own; operations by name; hooks around the built-in steps; command-line programs with your operations in them.

## Installation

```bash
go get github.com/whhhh1500/goimgtools
```

Command-line tool:

```bash
go install github.com/whhhh1500/goimgtools/cmd/goimgtools@latest
```

Requires Go 1.26 or later. Go 1.27 rewrote the standard library's `compress/flate`, so PNG files written at levels 1 to 6 (not their pixels) differ between the two (the default level, 7, and 8 and 9 do not use it); the measurements in these documents were made with Go 1.27.

## Quick start

Open an input, add operations, choose the output, write. Operations run in the order they are called; an error anywhere is returned by the final write.

```go
err := goimgtools.Open("in.jpg").
    AutoOrient().                          // correct orientation from EXIF
    Resize(1536, 0).                       // width 1536, height proportional
    Flatten(color.White).                  // white background for transparent areas
    Composite(goimgtools.Open("logo.png"), goimgtools.CompositeOptions{
        Gravity: goimgtools.SouthEast, Left: -24, Top: -24, // bottom right, 24-pixel margin
    }).
    JPEG(goimgtools.JPEGOptions{Quality: 85}).
    ToFile("out.jpg")
```

The same on the command line, and a whole directory:

```bash
goimgtools -rotate auto -resize 1536x1536 -no-enlarge -flatten white -watermark logo.png -quality 85 in.jpg out.jpg
goimgtools batch -resize 1920x1920 -no-enlarge -quality 80 -format jpeg in_dir out_dir
```

## What it does

| | |
|---|---|
| Size and shape | Resize (10 interpolation kernels, 5 fit modes, smart crop by entropy or attention), crop, trim, extend, flip, rotation by any angle, affine, perspective and quadrilateral transforms, tile pyramids (Deep Zoom, Google Maps, IIIF, Zoomify) |
| Colour and levels | Grayscale, modulate, negate, linear levels, gamma, threshold, tint, normalize, auto contrast, equalize, posterize, solarize, curves, 3D colour lookup tables (`.cube`), channel mixing (recomb), local contrast (CLAHE) |
| Filters | Gaussian and box blur, sharpening (unsharp masking included), median and rank filters, dilate and erode, convolution kernels of your own, Pillow's enhancements (colour, contrast, brightness, sharpness) and built-in filters (emboss, contour, find edges…) |
| Channels | Flatten, unflatten, add or remove alpha, extract and join channels, Boolean operations between images and between bands |
| Composing and drawing | Image watermarks (nine positions, proportional size, rotation, tiling, opacity, blend modes), rectangles with round corners, ellipses, polygons and lines with smooth edges, flood fill, blank and noise canvases, grids of images (sharp's `join`), PDF pages |
| Text | Fonts of the system or your own with fallback per character; shaping by the font's tables (the scripts of India, Thai, Arabic and the others that join, reorder or stack), right-to-left text by the Unicode Bidirectional Algorithm, colour emoji, stroke, shadow |
| Invisible watermarks | Up to 32 bytes (a user ID, an order number) hidden in the picture and read back with the key, without the original: a blind mark that survives saving again, resizing, cropping, turning, brightness and contrast and screenshots, one against leaks that also survives a photograph of a screen, and one that is read in about 10 ms and 2MB but does not survive resizing or turning ([Invisible watermarks](docs/watermark.md)) |
| Metadata | ICC profiles (matrix, lookup-table and grey; CMYK converted to sRGB through its profile) kept or converted to sRGB or to another profile; resolution kept or set; EXIF, XMP and IPTC kept on request, EXIF fields set |
| Animation | Animated GIF, WebP and PNG (APNG) read and written in any of the three, frame delays and loop count |
| Output targets | The quality that reaches a file size (`MaxFileSize`) or that still looks the same (`MinSSIM`) |
| Inspection | Metadata without decoding, checking that files decode, comparing two images (PSNR, SSIM), statistics (average and main colours, whether it is grey or transparent in fact), perceptual hashes, BlurHash and ThumbHash placeholders, reading EXIF, XMP and IPTC ([Usage](docs/usage.md#inspecting-and-checking-images)) |

## Formats

| Format | Read | Write |
|---|---|---|
| JPEG | ✓ | ✓ |
| PNG, APNG | ✓ | ✓ |
| WebP | ✓ (an animation's first frame, or every frame with `Animated()`) | ✓ lossy, lossless, near-lossless, animated |
| GIF | ✓ including animation | ✓ including animation |
| TIFF | ✓ including BigTIFF, CMYK, Lab, floating point, JPEG, zstd and WebP compression | ✓ including JPEG compression, tiles and pyramids |
| BMP, QOI, TGA, Netpbm (PBM, PGM, PPM, PAM, PFM) | ✓ | ✓ |
| ICO, CUR, ICNS | ✓ the largest image | ✓ ICO and ICNS, one or several sizes |
| PSD, PSB | ✓ the composite image | — |
| PCX, SGI, XBM, XPM, DDS, FITS | ✓ | — |
| SVG | ✓ drawn at the size asked for | — |
| PDF | — | ✓ one page, or one for each image with `Pages` |

<details>
<summary>How each format is read without decoding the whole image</summary>

| Format | Reading method |
|---|---|
| PNG | Row-by-row streaming; interlaced (Adam7) images are staged pass by pass, then emitted row by row. APNG: the default image, every frame with `Animated()` |
| JPEG | Baseline: row-by-row streaming; progressive: DCT coefficients are staged and rows reconstructed after the final scan |
| WebP | Lossy: streaming by macroblock row; lossless: only the maximum back-reference window defined by the format (about 4.2MB) is retained |
| GIF | Row-by-row streaming; interlaced images handled as for PNG |
| BMP | Rows read by file offset |
| TIFF | Row-by-row streaming decompression; JPEG-compressed TIFFs as libtiff, libvips and sharp write them |
| ICO, CUR | The largest image (the one with the most colours among those as large): a PNG one streamed, a bitmap one (at most 256×256) whole; several sizes are written as PNG, each resized from the image kept in working storage |
| ICNS | The largest image, PNG or the older run-length ones, the PNG streamed; written as square PNG images of the standard sizes, as iconutil writes them |
| PSD, PSB | The composite image (every colour mode, 1 to 32 bits, with its transparency), a band of rows at a time, each channel read where it is stored |
| PCX, SGI, XBM, XPM, DDS, FITS | A band of rows at a time (PCX: every depth and palette; SGI: 8 and 16 bits, with alpha; XBM and XPM as X11 reads them; DDS: the top image, uncompressed or BC1 to BC5 and BC7; FITS: the first image, integers and floats): rows stored from the bottom up are read where they lie, block-compressed ones a row of blocks at a time, the text formats through a small buffer |
| QOI | Streaming both ways; written as Pillow writes it, marked sRGB |
| TGA | Colour-mapped, 15 to 32-bit colour, grey, compressed or not, from any corner, TGA 2.0 alpha attributes: stored rows by file offset, compressed ones streamed (bottom-up ones through working storage); written run-length compressed, Pillow's bytes but for a palette with transparency |
| SVG | Shapes, paths, transforms, fills and strokes with dashes, joins and caps, gradients, opacity, CSS, use and symbol, clip paths, masks, patterns, markers, filters (every primitive), text in installed fonts (shaped, right to left, vertical, variable fonts, colour emoji), embedded pictures: drawn a band of rows at a time from the scene, its outlines built once |
| PDF | Written as the image is read: a page the size of the image at its resolution, lossless (a JPEG as it is) or JPEG with a quality, transparency as a soft mask, colour profile |
| Netpbm | Text or binary, any maximum, as Pillow scales it, PAM with transparency: rows read by file offset; written as PGM or PPM, Pillow's bytes |

Staged data is kept in memory up to 1/32 of the memory limit (2MB by default); beyond that it is written to temporary files, which are deleted after use (where none can be made it stays in memory, as far as the limit goes). The WebP encoders are the exception: what they stage of a large picture goes to a temporary file at once, whatever the limit. So does what `ToBytes` collects beyond 1MB (or 1/64 of the limit, where that is more).

</details>

## Compression

| Format | What it does | Measured |
|---|---|---|
| JPEG | Optimized Huffman tables, progressive scans searched as mozjpeg does, trellis quantization, the quantization tables of mozjpeg or jpegli, mozjpeg's overshoot deringing (sharp's bytes) | With jpegli's tables, 16% smaller than mozjpeg's defaults at equal SSIMULACRA2 on 14 images; with deringing, a screenshot at quality 50 as good as at 75 without it |
| PNG | Colour reduction to an adaptive palette; levels 8–9 try every row filter (oxipng's Brute) and compress with a port of libdeflate's near-optimal parsing, split into blocks by cost as zopfli does; level 10 compresses the rows with each filter to choose, then with a port of Zopfli on several cores | Levels 8–9: 0.9% smaller than oxipng `-o max` on 17 images, in less than half its time; level 10: 0.23% smaller than ECT `-9` on the same images |
| Lossy WebP | Spatial noise shaping, sharp YUV, trellis quantization, loop filter levels chosen by measurement, chroma error diffusion | 6.7% smaller than libwebp's default settings at equal SSIMULACRA2 on 14 images, 1.3% smaller than its best settings |
| Lossless WebP | Matches chosen along the cheapest path through the pixels | 5.1% smaller than libwebp's slowest setting on 17 images, in a quarter of its time |
| Near-lossless WebP | As libwebp's | Photographs 37% smaller than lossless; 7.3% smaller than cwebp's on 23 images |
| Animation | Only what changes between frames is stored; lossy LZW for GIF | 13 animated GIFs as lossy WebP: 26% smaller than with libwebp's animation encoder at its best lossy settings at equal SSIMULACRA2, 11% at equal PSNR |

See [Compression](docs/compression.md) for the methods and the measurements, and [Comparison with other tools](docs/comparison.md) for every capability against the strongest tool for it.

## Documentation

| Document | Contents |
|---|---|
| [Usage](docs/usage.md) | Inputs, operations, output, metadata and resource control; server-side use (error classes, cancellation, concurrency); watermarks; text; image inspection tools |
| [Invisible watermarks](docs/watermark.md) | Hiding a mark in a picture and reading it back: the three kinds, settings, how it works, measurements |
| [Compression](docs/compression.md) | Compression methods for JPEG, PNG, WebP and animated GIF, with measurements |
| [Command line](docs/cli.md) | All options; batch processing of directories |
| [Extending](docs/extending.md) | Custom operations, inputs and formats; operations by name; hooks; custom command-line programs |
| [Performance and benchmarks](docs/performance.md) | Memory control, multi-core processing, measurements and how to reproduce them |
| [Comparison with other tools](docs/comparison.md) | Every capability against the strongest tool for it (libvips, sharp, Pillow, cwebp, mozjpeg, jpegli, gifsicle): time, memory, quality and features, measured; what is behind and why |
| [Compatibility and comparisons](docs/compatibility.md) | Where output matches the standard library, Pillow or sharp byte for byte, intentional differences, comparison with libwebp |
| [Testing](docs/testing.md) | Test methods, verified platforms, fuzz testing |
| [Changelog](docs/CHANGELOG.md) | Changes by version |
| [API reference](https://pkg.go.dev/github.com/whhhh1500/goimgtools) | All types and methods |

## Limitations

- HEIC, AVIF and JPEG XL are not supported. Their codecs (Kvazaar and gen2brain/h265, aom and dav1d, libjxl) were tried as separate modules, translated to Go, and take far more memory than this library allows itself: hundreds of megabytes to encode a 12-megapixel photograph (cjxl itself, streaming, 196 to 268MB) and several gigabytes to compile. The `heic` and `avif` modules of 0.2.0 are no longer developed. A format can be added from outside with `RegisterFormat` (see [Extending](docs/extending.md)).
- Entropy decoding in JPEG is sequential (from `Threads(5)` the inverse DCT and the conversion of colour go to the other cores); with many threads it is the slowest stage of decoding a JPEG.
- Encoding a still GIF or a BMP is single-threaded (the strips or tiles of a compressed TIFF are compressed on the other cores); the optimal parse of lossless WebP (once the matches are found) and its second pass are sequential, so eight threads make it about twice as fast on screenshots and drawings, and 1.5 times on photographs.
- JPEG trellis quantization estimates code lengths from the standard Huffman tables (mozjpeg first collects statistics for the whole image): this library processes strips as a stream and does not retain the coefficients of the whole image for this purpose.
- `MaxFileSize` supports JPEG, lossy and near-lossless WebP, PNG, GIF and JPEG-compressed TIFF (and registered formats that provide `Quality`), not lossless WebP, BMP, other TIFF or animations.

A per-pixel adjustment of your own (beyond `Curves` and the other level operations) takes a few lines with `Pixels` (see the grayscale example in [Extending](docs/extending.md)), and a filter that needs neighbouring pixels can be a `Pipe` stage or a `Convolve` kernel.

## Versioning

The API was settled once, after 0.1.0 (a few names changed then: see "Upgrading from 0.1.0" in the [changelog](docs/CHANGELOG.md)). Since then releases only add to it:

- Nothing exported is removed, renamed or changed in its signature; every push checks this with `apidiff`, and `tests/api_lock_test.go` fixes the basic API's signatures, the fields of its options and results and the values of its constants at compile time.
- An interface that code of your own implements (an `Operation`, a `pipeline.Source`) never gains a method: new capabilities come as optional interfaces.
- Output may change where it becomes more faithful (as JPEG files becoming libjpeg-turbo's); such changes are listed under "Upgrading" in the [changelog](docs/CHANGELOG.md).
- Invisible watermarks made by a release are read by every later one (`tests/watermark_compat_test.go` reads marks made by 0.2.0).

A release that has to break the API would be a new major version.

## Contributing

Issues and pull requests are welcome; see the [contributing guide](.github/CONTRIBUTING.md).

## License

MIT ([LICENSE](LICENSE)). The only dependencies are `golang.org/x/image`, `golang.org/x/text` (font parsing, the bidirectional classes of Unicode), `golang.org/x/sys` (processor features) and `github.com/go-text/typesetting` (HarfBuzz's text shaper in Go). Code ported from other projects keeps its license; [licenses/THIRD-PARTY.md](licenses/THIRD-PARTY.md) gives the origin of each file.

<details>
<summary>Code ported from other projects</summary>

| From | What | License |
|---|---|---|
| The Go standard library, `golang.org/x/image`, `golang.org/x/text` | Adapted code | BSD ([licenses/LICENSE-GO](licenses/LICENSE-GO)) |
| libjpeg-turbo, mozjpeg | The JPEG decoder's inverse DCTs and upsampling, the encoder's forward DCT, colour conversion and downsampling; trellis quantization | [licenses/LICENSE-LIBJPEG-TURBO](licenses/LICENSE-LIBJPEG-TURBO) |
| Pillow | Blur and unsharp mask | MIT-CMU ([licenses/LICENSE-PILLOW](licenses/LICENSE-PILLOW)) |
| libwebp | Parts of the lossy WebP encoder, the WebP decoder's colour conversion | BSD and patent grant ([licenses/LICENSE-LIBWEBP](licenses/LICENSE-LIBWEBP)) |
| jpegli | JPEG quantization tables | BSD ([licenses/LICENSE-JPEGLI](licenses/LICENSE-JPEGLI)) |
| libdeflate | The DEFLATE compressor | MIT ([licenses/LICENSE-LIBDEFLATE](licenses/LICENSE-LIBDEFLATE)) |
| zopfli | Its block splitting | Apache 2.0 ([licenses/LICENSE-ZOPFLI](licenses/LICENSE-ZOPFLI)) |
| oxipng | The PNG row filter search | MIT ([licenses/LICENSE-OXIPNG](licenses/LICENSE-OXIPNG)) |

</details>
