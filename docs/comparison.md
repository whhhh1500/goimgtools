English | [中文](zh-CN/comparison.md)

# Comparison with other tools

Every capability of this package set against the strongest tool there is for it: the same task, the same input, both numbers measured on the same machine. A row is **ahead**, **level** or **behind**; what is behind is listed at the end, with the gap and why it is left.

Measured on 22 and 23 November 2026 (this package's numbers in the rows of trim, `normalize`, `equalize`, `autocontrast` and `enhance:contrast` again on 1 January 2027, when they came to read the image twice instead of keeping a copy of it in a temporary file of 91.6MB, in about 0.06s more, and the same day those of the rows that rotate by 90° or 180° and flip, when a JPEG that is only turned came to be turned as its own samples, of the ICO of four sizes and the ICNS, when their sizes came to be made in one reading of the image, and of the tiles, when the rows they keep came to take three bytes a pixel instead of four, and of `clahe`, when it came to make half a window's height of rows at a time; the default of the animated WebP row and the lossy WebP row of Quality again on 27 November, when the conversion of colours for lossy WebP changed, and the memory and temporary files of the JPEG to lossy WebP rows the same day, when what that encoder stores came to go to temporary files; this package's numbers in the rows that write palettes, GIF and PNG of 256 colours, again on 11 December, when the memory they take came down; this package's numbers in the rows that rotate by 90° or 180° and flip again on 13 December, when the way they go through the store changed; this package's numbers in the rows of the logo in the corner, of the logo at 20% of the width with multiply and of the text watermark again on 17 December, when the overlay came to be read along with the image and the rows it does not reach to go on as decoded; every tool's numbers in the rows of PNG to PNG at the same size and of PNG to lossless WebP, and this package's in those of the text watermarks and of lossless WebP at effort 9, again on 21 December, when the tables of these compressors came to be kept up faster and fonts to be opened only as text needs them; this package's times in the rows of lossy, lossless and near-lossless WebP, of JPEG with trellis or progressive, and of `convolve`, `median:7`, `rank`, the Pillow rotation and the libvips sharpening again on 22 December, when these came to do less over again; this package's numbers in every row that changed by 7% or by 0.8MB again on 23 December, when most operations came to run as vector code and less to be staged in memory, the others left as they were, and those of the animations and of the rotation by 30° once more the same day, when their pictures came to be kept in temporary files and the turned one to be read in longer runs: that series ran a few per cent slower and about 0.3MB higher than the ones before, for the version before as well; the memory and temporary files of this package in the rows of lossless and near-lossless WebP again on 31 December, when that encoder came to use its working memory over again, the times, which did not change, left as they were): Windows 10, Intel Core i7-12700K, Go 1.27.1. The others: libvips 8.18.7 (its `vips` and `vipsthumbnail` programs, built with mozjpeg, libpng, libwebp, cgif and librsvg), sharp 0.35.5 on Node 24.14.1, Pillow 12.1.1 on Python 3.14.3, libwebp 1.6.0 (`cwebp`, `dwebp`), jpegli at commit 031a007, gifsicle 1.98, LittleCMS (through Pillow's `ImageCms`), and SSIMULACRA2 and butteraugli from libjxl.

- **Time** is the best wall time of three runs of a whole process (start, read, work, write). **Memory** is the largest of the three runs' peaks of the working set (the memory the process held resident) as the operating system records it; where a second figure follows a slash, it is the peak of private (committed) memory, what the process had asked the system for whether resident or not, decoders' and encoders' buffers included. **Temporary files** are what the process wrote less its output (the system's count of bytes written); they are given where there are any. A process that only starts takes 6.8MB here (13.5MB private), 7.8MB for `vips` (4.0MB), 57MB for Node with sharp loaded (31MB), 18.2MB for Python with Pillow loaded (13.1MB). A MB is 2^20 bytes, in file sizes too.
- Memory is ranked before time. In the first table a row whose memory is lower and whose time is within a tenth is ahead; in the tables of the other features memory within 5% of the smallest of the others is level, and the time is noted when it is more than twice the fastest's (and more than 0.05s apart).
- Runs vary: times by up to a tenth from one series to the next, memory by a few MB where a collection falls (the SVG row has measured 38–49MB). Rows where the tools do not do the same work say so.
- One thread each, unless a row says otherwise: `-threads 1` here, `VIPS_CONCURRENCY=1` for libvips and `sharp.concurrency(1)` (libvips still writes on a thread of its own, so its CPU time is given where it is more than its wall time).
- Inputs of 6000×4000 pixels: a baseline JPEG (4:2:0, 7.6MB), the same picture as a PNG (42MB), a lossy WebP, a GIF and an uncompressed TIFF. This is the “test picture” of these documents: a smooth colour gradient with noise, made for the purpose, not a photograph. How long a compressed format takes and how large its file is depend on what the picture shows, so on photographs those numbers, and how the tools compare in them, can be quite different; most rows of [Quality](#quality) are measured on photographs.

## Speed and memory

Each cell: time, peak working set / peak private memory, and for the writers the file; temporary files where there are any.

| Task | goimgtools | libvips | sharp | Pillow | Others | Verdict |
|---|---|---|---|---|---|---|
| JPEG to a JPEG 1536 wide | 0.10s, 8.7 / 14.9MB with `FastShrinkOnLoad` (as the others shrink while decoding); 0.21s, 9.8 / 16.2MB without | `vipsthumbnail` 0.14s, 48.6 / 37.0MB | 0.19s, 87.3 / 85.1MB | 0.25s, 61.6 / 56.3MB with `draft`; 0.32s, 142 / 137MB without | | ahead |
| JPEG to JPEG, same size | 0.16s, 7.7 / 14.0MB | 0.16s, 32.8 / 21.2MB | 0.24s (0.28s of CPU), 217 / 216MB | 0.24s, 204 / 199MB | | memory ahead, time level; with 4 threads 0.10s, 13.0 / 19.7MB against 0.11s, 40.5 / 29.0MB |
| PNG to a PNG 1536 wide | 0.43s (0.42s of CPU), 13.9 / 21.3MB, a file of 2.05MB | `vipsthumbnail` 0.37s (0.42s of CPU), 40.5 / 36.0MB, 3.79MB | 0.41s (0.50s of CPU), 86.4 / 91.6MB, 3.79MB | 0.61s, 142 / 137MB, 2.28MB | | memory and file ahead, CPU time level, time **behind** by 0.06s (libvips writes on a thread of its own); with 4 threads ahead (0.24s against 0.35s) |
| PNG to PNG, same size | 1.66s, 13.0 / 19.9MB, 40.3MB (level 7, the default); 1.39s, 9.9 / 15.7MB, 41.9MB (level 6); 1.15s, 9.9 / 15.7MB, 42.0MB (level 4) | 1.37s (1.64s of CPU), 26.8 / 21.5MB, 40.6MB (`filter=all`); 1.13s (1.44s of CPU), 63.1MB (its default, unfiltered) | 1.43s (1.70s of CPU), 77.6 / 79.6MB, 40.6MB (`adaptiveFiltering`); 1.18s, 63.1MB (default) | 1.77s, 114 / 108MB, 40.6MB | | memory ahead; against libpng's filtered file 0.8% smaller in the same CPU time, 22% more time (libvips writes on a thread of its own); at level 4 faster for a file 3% larger (with 4 threads: 0.79s, 18.0 / 26.3MB against 1.12s for the unfiltered file) |
| PNG to JPEG, same size (PNG decoding) | 0.30s, 8.6 / 14.9MB | 0.32s (0.39s of CPU), 25.2 / 20.7MB | 0.46s, 211 / 216MB | 0.45s, 204 / 199MB | | memory ahead, time level |
| JPEG to lossy WebP, quality 75 | 3.28s, 15.5 / 22.4MB, 3.32MB, 42.2MB to temporary files (effort 5, the default); 2.07s, 15.5 / 22.4MB, 3.24MB (effort 3); 1.25s, 15.5 / 22.5MB, 2.66MB (effort 1) | 1.84s, 198 / 191MB, 3.43MB | 1.91s, 246 / 250MB; 6.27s, 425 / 434MB, 3.40MB (effort 6, `smartSubsample`) | 3.77s, 314 / 315MB | `cwebp` 1.81s, 207 / 206MB, 3.44MB; 15.0s, 294 / 288MB, 3.35MB (`-m 6 -af -sharp_yuv`, its best) | ahead: the default makes files as small as cwebp's best settings (see Quality) in 0.22 of its time and 0.05 of its memory; effort 1 is faster than cwebp's default, its files 5% smaller at equal SSIMULACRA2 and the same at equal butteraugli |
| PNG to lossless WebP | 3.48s, 18.2 / 25.3MB, 27.6MB, 93.8MB to temporary files | 8.64s, 753 / 796MB, 28.4MB | 9.05s, 803 / 852MB | 10.4s, 785 / 827MB | `cwebp -lossless` 8.52s, 678 / 719MB, 28.4MB | ahead in all three |
| Lossy WebP to a JPEG 1536 wide | 0.35s, 11.6 / 18.0MB with `FastShrinkOnLoad`; 0.36s, 12.1 / 18.9MB without | `vipsthumbnail` 0.24s (0.34s of CPU), 29.1 / 110MB | 0.31s (0.36s of CPU), 84.3 / 161MB | 0.77s, 394 / 391MB | | memory ahead, CPU time level (0.34s each) |
| Lossy WebP decoded (to BMP) | 0.33s, 8.5 / 14.9MB | 0.33s, 200 / 354MB (to TIFF) | | | `dwebp` 0.31s, 78.9 / 75.1MB | memory ahead, time level (6% more) |
| GIF to a JPEG 1536 wide | 0.15s, 9.8 / 15.8MB | 0.19s, 155 / 127MB | 0.26s, 198 / 192MB | 0.20s, 45.2 / 40.0MB | | ahead |
| TIFF to a JPEG 1536 wide | 0.12s, 11.7 / 18.3MB | 0.31s, 80.7 / 76.1MB | 0.37s, 135 / 140MB | 0.36s, 236 / 232MB | | ahead |
| JPEG to a GIF 1536 wide | 0.33s, 15.3 / 21.8MB, 432KB, 6.0MB to temporary files | | 2.02s, 128 / 136MB, 488KB | 0.58s, 142 / 137MB, 399KB | | ahead |
| Blur, sigma 2 (JPEG in and out) | 0.28s, 11.8 / 18.4MB; with `MethodLibvips` (libvips' kernel to the byte) 0.24s, 11.7 / 18.2MB | 0.15s (0.19s of CPU), 31.7 / 20.0MB | 0.30s, 269 / 276MB | 0.60s, 295 / 291MB | | memory ahead, time **behind** libvips (see Behind), level with sharp |
| Sharpen, sigma 2 | 0.35s, 12.0 / 18.6MB | 1.00s, 34.8 / 22.7MB | 1.10s, 220 / 218MB | 0.72s, 295 / 291MB | | ahead |
| Rotate 90° | 0.24s, 12.4 / 18.9MB, 45.8MB to temporary files | 0.17s (0.25s of CPU), 97.1 / 85.7MB | 0.34s, 267 / 275MB | 0.29s, 204 / 199MB | | memory ahead (an eighth), time **behind** libvips (it holds the whole image) |
| Rotate 30° | 0.50s, 14.2 / 20.7MB, 97.8MB to temporary files | 0.43s (0.56s of CPU), 98.6 / 87.3MB | 0.57s (0.81s of CPU), 402 / 406MB | 1.46s, 377 / 372MB | | memory ahead, time **behind** libvips |
| Greyscale | 0.20s, 8.6 / 14.8MB | 0.18s (0.30s of CPU), 30.1 / 18.5MB | 0.30s (0.44s of CPU), 221 / 219MB | 0.26s, 135 / 130MB | | memory ahead, CPU time ahead |
| Brightness, saturation and hue | 0.27s, 9.3 / 15.5MB | | 1.13s, 230 / 228MB | | | ahead |
| A logo laid on | 0.18s, 9.6 / 16.0MB | | 0.29s (0.42s of CPU), 217 / 215MB | 0.27s, 204 / 199MB | | ahead |
| Animated GIF (18 frames, 768×512) to 384 wide | 0.46s, 19.1 / 25.8MB, 920KB, 34MB to temporary files; 0.22s, 19.0 / 25.5MB, 925KB (effort 1) | | 2.09s, 75.3 / 75.8MB, 1.34MB | | gifsicle 0.32s, 17.9 / 17.0MB, 1.35MB (its default sampling); 0.47s, 21.1 / 20.6MB, 1.36MB (`--resize-method lanczos3 -O3`) | file ahead (a third smaller), time ahead at effort 1 (at the default level with gifsicle's `-O3`), memory **behind** gifsicle by 1MB |
| Animated GIF to animated WebP | 0.42s, 15.5 / 22.2MB, 835KB, 90MB to temporary files (effort 1); 1.03s, 15.7 / 22.3MB, 913KB (the default) | 0.57s, 29.9 / 20.6MB, 924KB | 0.64s, 78.4 / 78.4MB, 923KB | 0.47s, 35.0 / 31.4MB, 1.28MB | | ahead at effort 1 by working set and file; private memory 1.6MB above libvips' |

With four threads (`-threads 4`, `VIPS_CONCURRENCY=4`, `sharp.concurrency(4)`):

| Task | goimgtools | libvips | sharp |
|---|---|---|---|
| JPEG to a JPEG 1536 wide | 0.09s, 12.4 / 18.9MB (`FastShrinkOnLoad`); 0.11s, 17.4 / 24.4MB | 0.14s, 87.0 / 75.0MB | 0.16s, 99.0 / 95.2MB |
| JPEG to JPEG, same size | 0.10s, 13.0 / 19.7MB | 0.11s, 40.5 / 29.0MB | 0.24s, 226 / 225MB |
| PNG to a PNG 1536 wide | 0.24s, 20.7 / 30.9MB | 0.35s, 75.4 / 71.1MB | 0.41s, 118 / 120MB |
| PNG to PNG, same size | 0.64s, 19.8 / 29.2MB, 40.3MB | 1.10s, 31.5 / 27.1MB, 63.1MB | 1.16s, 82.6 / 84.9MB, 63.1MB |
| JPEG to lossy WebP | 0.93s, 18.8 / 26.7MB; 0.41s, 18.7 / 26.8MB (effort 1) | 1.82s, 198 / 193MB | 1.88s, 249 / 250MB |
| PNG to lossless WebP | 2.73s, 26.6 / 34.7MB | 8.30s, 752 / 796MB | 8.62s, 803 / 853MB |
| Blur, sigma 2 | 0.12s, 21.7 / 28.5MB; with `MethodLibvips` 0.11s, 20.1 / 27.6MB | 0.12s, 34.8 / 23.4MB | 0.27s, 273 / 278MB |
| Sharpen, sigma 2 | 0.15s, 23.9 / 31.5MB | 0.32s, 45.4 / 33.3MB | 0.43s, 233 / 229MB |
| Rotate 90° | 0.17s, 15.8 / 21.9MB | 0.17s, 100 / 88.8MB | 0.33s, 270 / 276MB |
| Rotate 30° | 0.30s, 22.1 / 29.0MB | 0.21s, 104 / 93.7MB | 0.41s, 402 / 409MB |

## Quality

| Capability | Test | Metric | goimgtools | The others | Verdict |
|---|---|---|---|---|---|
| Downscaling (Lanczos 3) | The 24 Kodak photographs to 300 wide, and the 6000×4000 PNG to 1536 wide, against the exact Lanczos 3 convolution (each channel resized in 32-bit floats, rounded once) | Mean PSNR; the largest difference of a channel | Default method: 55.7dB, 1 (Kodak); 54.7dB, 1 (24 megapixels). `MethodPillow` and `MethodLibvips` give those tools' pixels to the byte | sharp and `vips resize`: 53.6dB, 15; 54.0dB, 2. Pillow: 56.2dB, 19; 57.7dB, 1 | level: all are beyond what can be seen; the default has the smallest largest error, Pillow the best mean (its pixels are an option here) |
| JPEG encoding | The 24 Kodak photographs at 7 qualities; the size needed for the same score, against mozjpeg with all its options (trellis, optimized scans, table 3, overshoot deringing) | File size at equal SSIMULACRA2 / equal butteraugli (3-norm) | `Progressive`, `Trellis`, `QuantTableJpegli`: 10.7% / 9.8% smaller. With mozjpeg's table 3: 1.8% / 1.8% smaller. The default (libjpeg-turbo's bytes): 11.5% / 6.5% larger | jpegli: 6.7% / 13.0% smaller. libvips' default: 10.1% / 8.0% larger | ahead of mozjpeg; against jpegli ahead by SSIMULACRA2 (4.0 points), **behind** by butteraugli (3.2 points) |
| Lossy WebP encoding | The same 24 photographs at 6 qualities, against `cwebp -m 6 -af -sharp_yuv` | The same two | Default: 0.3% larger / 0.7% smaller. Effort 1: 4.2% / 6.6% larger | `cwebp` default: 9.9% / 6.5% larger | level with libwebp's best, in a quarter of its time |
| Colour management | A grid over the whole cube of colours tagged with Display P3, Adobe RGB and two CMYK profiles of lookup tables (RSWOP, Chemical proof), converted to sRGB | Difference from LittleCMS (perceptual intent) | Largest difference 1; 0.7% to 1.7% of the values differ, none by more than 1 | LittleCMS is the reference | level |
| Lossless sizes (PNG, GIF, WebP) | See [Compression](compression.md) | File size | 17 PNG images: level 9 is 13.35% below level 7 where oxipng 10.2 `-o max` is 12.5%, level 10 is 0.23% smaller than ECT 0.9.5 `-9`. Three animated GIFs: 0.2–0.45% smaller than gifsicle `-O3`. Lossless WebP: 2.8% smaller than `cwebp -lossless` (the table above) | oxipng, ECT, gifsicle, cwebp | ahead |
| Colours reduced to 256 (PNG with a palette, GIF) | The 24 Kodak photographs, each tool's own reduction and dithering | Total size; mean SSIMULACRA2 / butteraugli | PNG 5.35MB, GIF 6.17MB; 83.19 / 0.875 | libvips and sharp (libimagequant for PNG, cgif for GIF): 5.58MB at 80.01 / 1.119, 6.30MB at 78.25 / 1.439. Pillow: 5.90MB and 6.89MB at 61.17 / 3.818 | ahead: smaller files and better scores |
| Lossy GIF | The 24 photographs, `GIFOptions.Lossy` against gifsicle's `--lossy`, each at several settings (the same number is not the same loss: 24 here scores 60.25, gifsicle's 81.46) | File size at equal SSIMULACRA2 | 13% smaller than gifsicle at its scores around 80, 20% around 76, 24% around 71 (`Lossy` 8, 12, 16 against gifsicle's 24–60, 80–120, 120–200) | gifsicle 1.98 `-O3` | ahead |
| Near-lossless WebP | The 24 photographs at 60 | Total size; mean scores | 6.61MB, 92.80 / 0.343 | cwebp, libvips and sharp: 6.79MB, 92.79 / 0.337 | ahead: 2.8% smaller for the same scores |
| JPEG options at quality 85 | The 24 photographs: the default, trellis quantization, 4:4:4, overshoot deringing, and JPEG inside TIFF | Total size at the same scores | 2.09MB (80.25 / 0.954); trellis 1.88MB; 4:4:4 2.48MB; deringing 2.09MB; in TIFF 2.10MB | libvips within 0.2% of each; sharp and Pillow 1.1–1.6% smaller, as they write optimized Huffman tables by default (with `Optimize`, `-jpeg-optimize`, the file here is sharp's to the byte; trellis with it 0.15% smaller than sharp's, 0.03 lower by SSIMULACRA2). Pillow's JPEG in TIFF: 5.74MB at 85.62 (a different encoder set-up) | level |

## The other features

Every other feature, one thread, on the same test picture unless a heading says otherwise, against each tool that does the same (made by `bench_more.ps1`, the tables by `mktable.py`). Each cell: time, peak working set / peak private memory, what went to temporary files when anything did, and for writers and animations the file. The verdict weighs the working set against the smallest of the others' (within 5% is level), and notes the time when it is more than twice the fastest's.

#### Reading: each format to a JPEG of 1536 wide

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| in.bmp | 0.08s, 9.6MB / 16.0MB |  |  | 0.28s, 144MB / 139MB |  | less memory |
| in.qoi | 0.16s, 9.4MB / 15.6MB |  |  | 26.48s, 186MB / 254MB |  | less memory |
| in.ppm | 0.09s, 9.5MB / 15.8MB |  |  | 0.27s, 144MB / 139MB |  | less memory |
| in.tga | 0.10s, 9.5MB / 15.9MB |  |  | 0.30s, 146MB / 141MB |  | less memory |
| in.psd | 0.12s, 9.5MB / 15.9MB |  |  | 0.30s, 162MB / 157MB |  | less memory |
| in.dds | 0.16s, 9.6MB / 15.9MB |  |  | 20.76s, 185MB / 252MB |  | less memory |
| in.fits | 0.08s, 8.8MB / 15.1MB |  |  | 0.16s, 55.2MB / 27.8MB |  | less memory |
| in.pcx | 0.21s, 9.4MB / 15.7MB |  |  | 0.40s, 146MB / 141MB |  | less memory |
| in.sgi | 0.11s, 9.4MB / 15.4MB |  |  | 0.31s, 162MB / 157MB |  | less memory |
| in.xbm | 0.18s, 8.8MB / 15.1MB |  |  | 0.31s, 169MB / 164MB |  | less memory |
| in.xpm | 0.22s, 9.1MB / 15.3MB |  |  | 18.59s, 169MB / 165MB |  | less memory |
| in_deflate.tif | 0.33s, 9.9MB / 16.0MB | vipsthumbnail: 0.51s, 81.2MB / 76.6MB | 0.58s, 135MB / 140MB | 0.54s, 237MB / 233MB |  | less memory |
| in_lzw.tif | 0.26s, 10.0MB / 16.2MB | vipsthumbnail: 0.57s, 81.2MB / 76.6MB | 0.63s, 136MB / 141MB | 0.58s, 238MB / 234MB |  | less memory |
| in_jpeg.tif | 0.19s, 16.7MB / 23.8MB | vipsthumbnail: 0.13s, 40.9MB / 36.1MB | 0.20s, 95.7MB / 100MB | 0.34s, 146MB / 142MB |  | less memory |
| in_pyr.tif | 0.24s, 16.8MB / 23.4MB | vipsthumbnail: 0.07s, 23.5MB / 18.8MB | 0.28s, 94.5MB / 99.2MB | 0.45s, 169MB / 141MB |  | less memory, 3.4 times the fastest's time |
| in_pyr.tif, -fast-shrink | 0.07s, 13.6MB / 25.7MB | vipsthumbnail: 0.08s, 23.4MB / 18.7MB |  |  |  | less memory |
| in_ll.webp | 0.39s, 17.1MB / 23.6MB, 1.4MB to temporary files | vipsthumbnail: 0.36s, 138MB / 123MB | 0.44s, 186MB / 189MB | 0.69s, 419MB / 415MB |  | less memory |
| in.ico | 0.02s, 9.1MB / 15.5MB |  |  | 0.13s, 43.2MB / 38.1MB |  | less memory |
| in.icns | 0.03s, 9.0MB / 15.0MB |  |  | 0.14s, 47.6MB / 42.8MB |  | less memory |
| in.svg | 0.25s, 26.5MB / 32.7MB | vipsthumbnail: 1.71s, 40.1MB / 34.1MB | 1.77s, 90.5MB / 96.2MB |  |  | less memory |
| in.svg to PNG, same size | 1.64s, 31.8MB / 37.9MB, 91.6MB to temporary files | 62.39s, 148MB / 205MB |  |  |  | less memory |

#### Writing: the test picture in each format, the same size

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| bmp | 0.15s, 8.6MB / 15.0MB, file 68.7MB |  |  | 0.21s, 114MB / 110MB, file 68.7MB |  | less memory |
| qoi | 0.26s, 8.5MB / 14.5MB, file 44.4MB |  |  | 23.14s, 198MB / 199MB, file 44.4MB |  | less memory |
| ppm | 0.15s, 8.6MB / 15.0MB, file 68.7MB |  |  | 0.21s, 114MB / 110MB, file 68.7MB |  | less memory |
| tga | 0.17s, 8.7MB / 15.0MB, file 68.5MB |  |  | 0.23s, 116MB / 111MB, file 68.7MB |  | less memory |
| pdf | 0.01s, 7.6MB / 14.0MB, file 7.2MB |  |  |  |  | this package only |
| pdf quality 85 | 0.17s, 8.6MB / 14.8MB, file 5.7MB |  |  | 0.27s, 127MB / 123MB, file 5.7MB |  | less memory |
| tiff none | 0.13s, 8.5MB / 14.9MB, file 68.7MB | 0.11s, 36.2MB / 24.9MB, file 68.7MB | 0.19s, 88.9MB / 87.0MB, file 68.7MB | 0.23s, 116MB / 112MB, file 68.7MB |  | less memory |
| tiff deflate predictor | 1.16s, 9.6MB / 16.2MB, file 45.8MB | 1.05s, 35.9MB / 25.1MB, file 44.9MB | 1.13s, 87.9MB / 87.4MB, file 44.9MB | 1.49s, 117MB / 112MB, file 63.1MB |  | less memory |
| tiff lzw predictor | 0.63s, 8.6MB / 15.1MB, file 50.8MB | 0.79s, 35.7MB / 24.8MB, file 50.8MB | 0.91s, 88.1MB / 87.4MB, file 50.8MB | 0.84s, 117MB / 112MB, file 74.0MB |  | less memory |
| tiff jpeg | 0.20s, 14.3MB / 21.0MB, 5.7MB to temporary files, file 5.7MB | 0.17s, 35.4MB / 25.8MB, file 5.7MB | 0.22s, 86.0MB / 88.0MB, file 5.7MB | 0.34s, 117MB / 112MB, file 16.0MB |  | less memory |
| tiff tiles 256 | 0.98s, 15.5MB / 22.0MB, file 52.8MB | 1.08s, 37.2MB / 25.6MB, file 47.3MB | 1.17s, 85.4MB / 83.1MB, file 47.3MB |  |  | less memory |
| tiff pyramid | 1.31s, 21.4MB / 28.6MB, 17.4MB to temporary files, file 70.3MB | 1.43s, 59.6MB / 58.5MB, file 61.2MB | 1.52s, 108MB / 116MB, file 61.2MB |  |  | less memory |
| ico 256 | 0.28s, 17.0MB / 24.3MB, file 46KB |  |  |  |  | this package only |
| ico 16,32,48,256 | 0.43s, 21.1MB / 29.2MB, file 28KB |  |  | 0.65s, 212MB / 208MB, file 37KB |  | less memory |
| icns standard sizes | 0.96s, 27.0MB / 34.1MB, 6.6MB to temporary files, file 1.9MB |  |  | 0.43s, 195MB / 190MB, file 2.3MB |  | less memory, 2.2 times the fastest's time |
| png level 1 | 0.27s, 9.2MB / 15.4MB, file 60.7MB | 0.69s, 33.6MB / 21.9MB, file 71.2MB | 0.70s, 82.0MB / 80.0MB, file 71.2MB | 1.07s, 114MB / 110MB, file 63.2MB |  | less memory |
| png level 4 | 0.96s, 9.3MB / 15.5MB, file 44.4MB | 1.15s, 33.6MB / 21.9MB, file 63.6MB | 1.21s, 81.8MB / 79.5MB, file 63.6MB | 1.49s, 114MB / 110MB, file 44.7MB |  | less memory |
| png level 9 | 12.75s, 24.7MB / 31.3MB, file 42.0MB | 1.39s, 33.7MB / 22.0MB, file 58.0MB; libvips filter=all: 3.63s, 33.7MB / 21.9MB, file 45.1MB | 1.45s, 82.0MB / 79.7MB, file 58.0MB | 3.33s, 114MB / 110MB, file 45.8MB |  | less memory, 9.2 times the fastest's time |
| png 256 colours | 1.55s, 15.5MB / 22.2MB, 91.6MB to temporary files, file 9.7MB | 5.56s, 132MB / 124MB, file 10.2MB | 5.61s, 180MB / 182MB, file 10.2MB | 1.84s, 314MB / 310MB, file 9.5MB |  | less memory |
| png level 10, 1536 wide | 18.90s, 62.4MB / 77.9MB, file 1.9MB |  |  |  |  | this package only |
| gif same size | 1.11s, 12.6MB / 19.1MB, 91.6MB to temporary files, file 11.7MB | 7.33s, 290MB / 309MB, file 12.5MB | 7.40s, 338MB / 366MB, file 12.5MB | 1.73s, 314MB / 310MB, file 11.6MB |  | less memory |
| gif lossy 24, 1536 wide | 0.31s, 14.3MB / 20.9MB, 6.0MB to temporary files, file 241KB |  |  |  |  | this package only |
| webp near-lossless 60 | 12.08s, 18.4MB / 24.8MB, 94.5MB to temporary files, file 15.2MB | 19.48s, 693MB / 752MB, file 15.1MB | 19.68s, 740MB / 808MB, file 15.1MB |  | cwebp: 19.68s, 618MB / 674MB, file 15.1MB | less memory |
| webp lossless effort 9 | 4.20s, 17.9MB / 24.6MB, 93.8MB to temporary files, file 27.6MB |  | 9.64s, 800MB / 852MB, file 28.3MB |  | cwebp: 44.31s, 1316MB / 1326MB, file 28.3MB | less memory |
| jpeg progressive | 0.54s, 9.2MB / 15.5MB, 68.7MB to temporary files, file 5.2MB | 0.53s, 170MB / 159MB, file 5.0MB | 0.56s, 218MB / 216MB, file 5.0MB | 0.52s, 280MB / 293MB, file 5.0MB |  | less memory |
| jpeg optimize | 0.20s, 8.1MB / 14.4MB, 19.1MB to temporary files, file 5.4MB | 0.18s, 170MB / 159MB, file 5.2MB | 0.32s, 218MB / 216MB, file 5.2MB | 0.36s, 280MB / 293MB, file 5.2MB |  | less memory |
| jpeg trellis | 0.62s, 9.2MB / 15.6MB, file 5.4MB | 1.35s, 170MB / 159MB, file 4.8MB | 1.36s, 218MB / 217MB, file 4.8MB |  |  | less memory |
| jpeg progressive trellis jpegli tables | 0.91s, 11.9MB / 18.5MB, 68.7MB to temporary files, file 4.7MB | 2.67s, 186MB / 187MB, file 3.9MB | 2.81s, 234MB / 245MB, file 3.9MB |  |  | less memory |
| jpeg 4:4:4 | 0.22s, 7.7MB / 14.0MB, file 7.0MB | 0.19s, 32.8MB / 21.2MB, file 6.7MB | 0.39s, 354MB / 354MB, file 6.1MB | 0.28s, 206MB / 201MB, file 6.7MB |  | less memory |
| jpeg overshoot deringing | 0.18s, 7.7MB / 14.1MB, file 6.0MB | 0.20s, 32.8MB / 21.2MB, file 5.7MB | 0.30s, 218MB / 216MB, file 5.2MB |  |  | less memory |
| jpeg -max-size 1MB | 0.35s, 13.2MB / 19.9MB, 42.8MB to temporary files, file 1012KB |  |  |  |  | this package only |
| jpeg -min-ssim 0.98 | 2.79s, 21.6MB / 28.6MB, 77.5MB to temporary files, file 7.0MB |  |  |  |  | this package only |
| deep zoom tiles | 0.36s, 30.2MB / 37.0MB, file 5.1MB | 0.33s, 41.7MB / 30.3MB, file 5.0MB | 0.71s, 94.3MB / 93.0MB, file 5.1MB |  |  | less memory |
| google tiles | 0.39s, 35.8MB / 43.3MB, file 5.1MB | 0.36s, 46.2MB / 34.6MB, file 4.9MB | 0.77s, 99.8MB / 97.6MB, file 5.1MB |  |  | less memory |
| zoomify tiles | 0.36s, 30.1MB / 37.0MB, file 5.1MB | 0.31s, 41.4MB / 29.9MB, file 4.9MB | 0.71s, 93.8MB / 91.5MB, file 5.1MB |  |  | less memory |

#### Options, JPEG in and out

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| crop 3000x2000 | 0.12s, 8.3MB / 14.6MB | 0.10s, 27.5MB / 17.7MB | 0.20s, 110MB / 110MB | 0.21s, 160MB / 155MB |  | less memory |
| trim | 0.31s, 9.5MB / 15.8MB |  | 4.58s, 269MB / 278MB | 0.39s, 412MB / 408MB |  | less memory |
| extend 100 mirror | 0.24s, 9.3MB / 15.7MB, 4.6MB to temporary files | 0.18s, 98.2MB / 86.8MB | 0.36s, 281MB / 287MB |  |  | less memory |
| flip | 0.22s, 9.3MB / 15.6MB, 45.8MB to temporary files | 0.17s, 98.9MB / 87.6MB | 0.35s, 269MB / 276MB | 0.29s, 298MB / 293MB |  | less memory |
| flop | 0.18s, 9.0MB / 15.2MB | 0.17s, 98.9MB / 87.6MB | 0.32s, 219MB / 217MB | 0.29s, 297MB / 293MB |  | less memory |
| rotate 180 | 0.23s, 9.4MB / 15.6MB, 45.8MB to temporary files | 0.20s, 98.9MB / 87.6MB | 0.36s, 269MB / 276MB | 0.29s, 298MB / 293MB |  | less memory |
| resize 1536 nearest | 0.14s, 8.8MB / 15.1MB | 0.12s, 42.9MB / 31.3MB | 0.16s, 86.8MB / 84.4MB | 0.19s, 126MB / 121MB |  | less memory |
| resize 1536 libvips method | 0.13s, 9.5MB / 15.7MB |  |  |  |  | this package only |
| resize 1536 pillow method | 0.14s, 9.9MB / 16.2MB |  |  |  |  | this package only |
| resize 1536 linear light | 0.21s, 11.7MB / 18.1MB | vipsthumbnail: 0.37s, 95.4MB / 83.9MB |  |  |  | less memory |
| resize 1536x1536 cover attention | 0.20s, 12.1MB / 18.4MB, 13.5MB to temporary files | vipsthumbnail: 0.16s, 53.4MB / 42.0MB | 0.23s, 100MB / 97.9MB |  |  | less memory |
| resize 1536x1536 cover entropy | 0.21s, 13.6MB / 19.8MB, 13.5MB to temporary files | vipsthumbnail: 0.16s, 53.4MB / 42.0MB | 0.24s, 100MB / 98.2MB |  |  | less memory |
| resize 1536x1536 contain | 0.17s, 9.9MB / 16.1MB |  | 0.18s, 92.2MB / 89.9MB | 0.34s, 144MB / 139MB |  | less memory |
| enlarge to 12000 wide | 0.71s, 15.7MB / 23.7MB | 2.55s, 40.1MB / 28.4MB | 2.85s, 638MB / 637MB | 1.29s, 847MB / 844MB |  | less memory |
| grayscale linear | 0.24s, 8.8MB / 14.8MB |  | 0.33s, 221MB / 219MB |  |  | less memory |
| sharpen mild | 0.20s, 9.5MB / 15.7MB |  |  |  |  | this package only |
| sharpen libvips | 0.61s, 13.1MB / 19.4MB | 0.96s, 35.0MB / 22.9MB | 1.06s, 220MB / 218MB |  |  | less memory |
| blur 10 | 0.27s, 13.0MB / 19.3MB | 0.27s, 32.0MB / 20.3MB | 0.36s, 269MB / 275MB | 0.59s, 297MB / 293MB |  | less memory |
| lut warm 9 | 0.28s, 9.2MB / 15.5MB |  |  |  |  | this package only |
| lut 33 | 0.29s, 12.4MB / 18.7MB |  |  | 0.62s, 299MB / 294MB |  | less memory |
| srgb from Display P3 | 0.21s, 9.1MB / 15.3MB | 0.25s, 30.7MB / 21.4MB | 0.42s, 217MB / 217MB | 0.45s, 298MB / 293MB |  | less memory |
| profile adobe-rgb | 0.25s, 9.3MB / 15.6MB |  |  |  |  | this package only |
| keep exif xmp iptc | 0.13s, 7.8MB / 14.1MB | 0.14s, 30.4MB / 21.2MB | 0.27s, 216MB / 217MB | 0.23s, 206MB / 201MB |  | less memory |
| exif fields | 0.16s, 7.8MB / 14.0MB |  |  |  |  | this package only |

#### Named operations (`Do`, `-op`), JPEG in and out

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| `affine:0.966,-0.259,0.259,0.966,white` | 0.45s, 13.8MB / 20.3MB, 97.8MB to temporary files | 0.44s, 98.2MB / 86.9MB | 0.60s, 344MB / 351MB | 0.78s, 397MB / 392MB |  | less memory |
| `arc:3000,2000,1500,1000,30,300,stroke=red,width=12` | 0.22s, 12.8MB / 19.2MB |  |  | 0.28s, 297MB / 293MB |  | less memory |
| `autocontrast:2` | 0.34s, 10.1MB / 16.3MB |  |  | 0.32s, 298MB / 293MB |  | less memory |
| `bandbool:and` | 0.21s, 8.8MB / 15.0MB | 0.17s, 29.1MB / 17.5MB | 0.25s, 220MB / 218MB |  |  | less memory |
| `boxblur:5` | 0.19s, 11.4MB / 18.0MB |  |  | 0.40s, 297MB / 293MB |  | less memory |
| `chord:3000,2000,1500,1000,30,300,fill=red` | 0.18s, 9.0MB / 15.2MB |  |  | 0.27s, 298MB / 293MB |  | less memory |
| `circle:3000,2000,1500,fill=#ff000080,stroke=blue,width=20` | 0.23s, 9.1MB / 15.3MB |  |  | 0.29s, 298MB / 293MB |  | less memory |
| `clahe:64,64` | 1.41s, 14.0MB / 20.6MB |  | 7.87s, 270MB / 276MB |  |  | less memory |
| `convolve:3,3,-1,-1,-1,-1,9,-1,-1,-1,-1` | 0.25s, 10.1MB / 16.2MB | 0.45s, 31.8MB / 20.2MB | 0.60s, 218MB / 216MB | 0.60s, 297MB / 293MB |  | less memory |
| `crop:1000,1000,4000,2000` | 0.13s, 8.4MB / 14.6MB |  |  |  |  | this package only |
| `curves:64:40,192:220` | 0.19s, 8.8MB / 15.0MB |  |  |  |  | this package only |
| `dilate:2` | 0.19s, 9.8MB / 16.0MB | 0.20s, 31.3MB / 19.6MB | 0.31s, 217MB / 215MB | 9.77s, 297MB / 293MB |  | less memory |
| `ellipse:3000,2000,2500,1500,fill=yellow,stroke=black,width=30` | 0.21s, 9.1MB / 15.4MB |  |  | 0.28s, 297MB / 293MB |  | less memory |
| `enhance:color,1.5` | 0.23s, 9.1MB / 15.4MB |  |  | 0.41s, 298MB / 293MB |  | less memory |
| `enhance:contrast,1.3` | 0.33s, 9.9MB / 16.1MB |  |  | 0.44s, 297MB / 293MB |  | less memory |
| `enhance:brightness,1.2` | 0.20s, 8.8MB / 15.0MB |  |  | 0.38s, 298MB / 293MB |  | less memory |
| `enhance:sharpness,2` | 0.25s, 9.5MB / 15.8MB |  |  | 0.59s, 298MB / 293MB |  | less memory |
| `equalize` | 0.34s, 9.9MB / 16.1MB | 0.22s, 96.1MB / 84.9MB |  | 0.32s, 297MB / 293MB |  | less memory |
| `erode:2` | 0.26s, 9.4MB / 15.6MB | 0.15s, 31.3MB / 19.7MB | 0.32s, 217MB / 215MB | 9.78s, 297MB / 293MB |  | less memory |
| `extend:200,200,200,200,mirror` | 0.26s, 9.4MB / 15.7MB, 9.2MB to temporary files |  |  |  |  | this package only |
| `extract-channel:green` | 0.18s, 8.8MB / 15.0MB | 0.13s, 29.1MB / 17.5MB | 0.29s, 169MB / 167MB | 0.27s, 229MB / 224MB |  | less memory |
| `filter:blur` | 0.33s, 9.4MB / 15.4MB |  |  | 0.82s, 297MB / 293MB |  | less memory |
| `filter:contour` | 0.27s, 9.6MB / 15.8MB |  |  | 0.60s, 298MB / 293MB |  | less memory |
| `filter:detail` | 0.24s, 9.7MB / 16.1MB |  |  | 0.49s, 298MB / 293MB |  | less memory |
| `filter:edge-enhance` | 0.26s, 9.5MB / 15.8MB |  |  | 0.55s, 298MB / 293MB |  | less memory |
| `filter:edge-enhance-more` | 0.27s, 9.6MB / 15.8MB |  |  | 0.60s, 297MB / 293MB |  | less memory |
| `filter:emboss` | 0.24s, 9.6MB / 15.9MB |  |  | 0.48s, 297MB / 293MB |  | less memory |
| `filter:find-edges` | 0.27s, 9.4MB / 15.4MB |  |  | 0.59s, 298MB / 293MB |  | less memory |
| `filter:sharpen` | 0.24s, 9.4MB / 15.6MB |  |  | 0.50s, 297MB / 293MB |  | less memory |
| `filter:smooth` | 0.22s, 9.6MB / 15.8MB |  |  | 0.48s, 297MB / 293MB |  | less memory |
| `filter:smooth-more` | 0.34s, 9.5MB / 15.5MB |  |  | 0.84s, 298MB / 293MB |  | less memory |
| `flatten:white` | 0.18s, 8.5MB / 14.8MB |  |  |  |  | this package only |
| `flip` | 0.22s, 9.4MB / 15.6MB, 45.8MB to temporary files |  |  |  |  | this package only |
| `flop` | 0.20s, 8.9MB / 15.3MB |  |  |  |  | this package only |
| `gamma:2.2` | 0.19s, 8.8MB / 15.0MB | 0.12s, 33.6MB / 21.9MB | 0.24s, 220MB / 218MB | 0.28s, 298MB / 293MB |  | less memory |
| `grayscale` | 0.20s, 8.3MB / 14.6MB |  |  |  |  | this package only |
| `grayscale:linear` | 0.24s, 9.0MB / 15.3MB |  |  |  |  | this package only |
| `line:100,100,5900,3900,100,3900,stroke=red,width=25` | 0.20s, 9.1MB / 15.2MB |  |  | 0.28s, 298MB / 293MB |  | less memory |
| `linear:1.2,-20` | 0.20s, 8.8MB / 15.0MB | 0.18s, 36.0MB / 24.4MB | 0.27s, 219MB / 217MB | 0.28s, 297MB / 293MB |  | less memory |
| `median:3` | 0.17s, 9.4MB / 15.6MB | 4.23s, 33.6MB / 22.0MB | 4.28s, 220MB / 218MB | 4.76s, 297MB / 293MB |  | less memory |
| `median:7` | 0.82s, 10.0MB / 16.2MB | 3.02s, 34.0MB / 22.3MB | 3.15s, 220MB / 218MB | 27.08s, 298MB / 293MB |  | less memory |
| `modulate:1.1,1.3,20` | 0.27s, 9.3MB / 15.7MB |  |  |  |  | this package only |
| `negate` | 0.20s, 8.8MB / 15.0MB | 0.17s, 33.1MB / 21.5MB | 0.33s, 219MB / 217MB | 0.28s, 298MB / 293MB |  | less memory |
| `normalize` | 0.41s, 10.0MB / 16.2MB |  | 1.21s, 285MB / 290MB |  |  | less memory |
| `pie:3000,2000,1500,1000,30,300,fill=red` | 0.19s, 9.0MB / 15.1MB |  |  | 0.28s, 298MB / 293MB |  | less memory |
| `polygon:500,500,5500,800,4000,3500,800,3000,fill=#00ff0080,stroke=black,width=10` | 0.26s, 9.1MB / 15.2MB |  |  | 0.30s, 298MB / 293MB |  | less memory |
| `posterize:3` | 0.20s, 8.8MB / 15.0MB |  |  | 0.28s, 297MB / 293MB |  | less memory |
| `rank:5,12` | 0.51s, 10.2MB / 16.3MB | 2.96s, 33.7MB / 22.0MB |  | 15.08s, 297MB / 293MB |  | less memory |
| `recomb:0.393,0.769,0.189,0.349,0.686,0.168,0.272,0.534,0.131` | 0.23s, 9.2MB / 15.4MB | 0.34s, 36.0MB / 24.3MB | 0.49s, 223MB / 221MB | 0.39s, 297MB / 293MB |  | less memory |
| `rect:500,500,5000,3000,fill=#0000ff60,radius=200` | 0.26s, 9.0MB / 15.2MB |  |  | 0.30s, 297MB / 293MB |  | less memory |
| `resize:1536,0` | 0.18s, 9.4MB / 15.7MB |  |  |  |  | this package only |
| `rotate:15,white,pillow,bicubic,expand` | 0.85s, 14.1MB / 20.5MB, 112MB to temporary files |  |  | 1.34s, 397MB / 392MB |  | less memory |
| `sharpen:2,libvips` | 0.60s, 13.1MB / 19.9MB |  |  |  |  | this package only |
| `solarize` | 0.19s, 8.8MB / 15.0MB |  |  | 0.27s, 298MB / 293MB |  | less memory |
| `threshold` | 0.23s, 9.0MB / 15.3MB |  | 0.29s, 221MB / 219MB | 0.28s, 229MB / 224MB |  | less memory |
| `threshold:128,channels` | 0.20s, 8.8MB / 15.1MB |  |  |  |  | this package only |
| `tint:#704214` | 0.24s, 9.1MB / 15.2MB |  | 0.33s, 222MB / 219MB | 0.31s, 297MB / 293MB |  | less memory |
| `transform:6000,4000,perspective,1,0.1,0,0.05,1,0,0.00002,0.00001` | 0.43s, 12.8MB / 19.0MB, 97.8MB to temporary files |  |  | 0.76s, 298MB / 293MB |  | less memory |
| `trim` | 0.32s, 9.6MB / 15.9MB |  |  |  |  | this package only |
| `blur:3,libvips` | 0.26s, 11.5MB / 18.0MB | 0.20s, 31.7MB / 20.0MB | 0.29s, 269MB / 276MB |  |  | less memory |
| `ensure-alpha:0.5` | 0.15s, 8.2MB / 14.5MB |  | 0.20s, 94.0MB / 92.3MB | 0.26s, 206MB / 201MB |  | less memory |
| `unflatten` | 0.17s, 8.2MB / 14.5MB |  | 0.27s, 95.9MB / 94.1MB |  |  | less memory |
| `remove-alpha` | 0.12s, 8.3MB / 14.7MB |  | 0.17s, 89.0MB / 87.0MB | 0.24s, 208MB / 203MB |  | less memory |
| `negate:alpha` | 0.15s, 8.7MB / 15.1MB |  | 0.19s, 94.8MB / 93.1MB |  |  | less memory |

#### Watermarks and text

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| logo, southeast | 0.16s, 9.8MB / 15.5MB |  |  |  |  | this package only |
| logo tiled, 30 degrees, opacity 0.3 | 0.19s, 11.8MB / 18.5MB |  | 0.42s, 218MB / 215MB | 0.31s, 206MB / 201MB |  | less memory |
| logo 20% wide, multiply | 0.18s, 10.4MB / 16.2MB |  |  |  |  | this package only |
| text watermark | 0.18s, 12.5MB / 18.9MB |  | 0.32s, 222MB / 216MB | 0.27s, 206MB / 201MB |  | less memory |
| text watermark tiled | 0.20s, 13.2MB / 19.4MB |  |  |  |  | this package only |
| invisible mark, blind | 0.46s, 14.8MB / 21.1MB |  |  |  |  | this package only |
| invisible mark, screen | 0.47s, 14.9MB / 21.3MB |  |  |  |  | this package only |
| text image, wrapped | 0.14s, 13.5MB / 20.7MB |  | 0.10s, 70.3MB / 71.2MB | 0.21s, 32.0MB / 26.8MB |  | less memory |

#### Animation (the GIF of 18 photographs, 768×512)

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| APNG to GIF | 0.95s, 18.5MB / 25.3MB, 82.5MB to temporary files, file 4.9MB |  |  | 0.61s, 41.3MB / 36.3MB, file 5.0MB |  | less memory |
| GIF to APNG | 1.16s, 21.9MB / 29.2MB, 112MB to temporary files, file 5.5MB |  |  | 0.67s, 57.8MB / 53.0MB, file 9.6MB |  | less memory |
| animated WebP to GIF | 1.16s, 17.6MB / 24.1MB, 81.0MB to temporary files, file 3.4MB | 4.11s, 48.4MB / 45.1MB, file 4.3MB | 4.24s, 96.6MB / 103MB, file 4.3MB | 1.50s, 47.5MB / 42.9MB, file 4.2MB |  | less memory |
| GIF lossy 24 | 0.74s, 18.0MB / 24.7MB, 81.0MB to temporary files, file 2.3MB |  |  |  | gifsicle: 1.08s, 16.3MB / 16.2MB, file 4.6MB | **more memory** |
| GIF effort 1, frame delay 50 | 0.52s, 17.4MB / 24.3MB, 81.0MB to temporary files, file 5.0MB |  |  |  | gifsicle: 0.20s, 10.9MB / 11.7MB, file 5.0MB | **more memory**, 2.6 times the fastest's time |
| GIF watermark | 1.18s, 17.9MB / 24.6MB, 81.0MB to temporary files, file 3.1MB |  |  |  |  | this package only |

#### Commands that only look

| Feature | goimgtools | libvips | sharp | Pillow | Other | Verdict |
|---|---|---|---|---|---|---|
| info | 0.01s, 7.1MB / 13.6MB | vipsheader: 0.01s, 8.9MB / 4.7MB | 0.08s, 57.6MB / 62.6MB | 0.09s, 22.3MB / 17.5MB |  | less memory |
| info, PSD | 0.01s, 7.5MB / 13.9MB |  |  | 0.11s, 24.4MB / 19.8MB |  | less memory |
| check JPEG | 0.10s, 7.9MB / 14.3MB | libvips avg: 0.13s, 27.3MB / 15.9MB |  | 0.18s, 114MB / 109MB |  | less memory |
| check PNG | 0.23s, 8.1MB / 15.0MB | libvips avg: 0.35s, 19.6MB / 15.4MB |  | 0.40s, 114MB / 109MB |  | less memory |
| compare | 0.19s, 9.1MB / 15.2MB |  |  |  |  | this package only |
| stats | 0.20s, 8.8MB / 15.2MB | 0.13s, 27.4MB / 16.0MB | 0.53s, 144MB / 142MB | 0.23s, 114MB / 109MB |  | less memory |
| hash | 0.08s, 7.5MB / 13.9MB |  |  |  |  | this package only |
| placeholder | 0.15s, 8.3MB / 14.6MB |  |  |  |  | this package only |
| exif | 0.01s, 7.2MB / 13.7MB |  |  | 0.09s, 22.5MB / 17.5MB |  | less memory |
| readmark blind | 0.31s, 42.0MB / 48.7MB |  |  |  |  | this package only |
| readmark, no mark | 1.23s, 45.6MB / 52.4MB |  |  |  |  | this package only |
| pages: 3 pictures to PDF | 0.02s, 8.8MB / 16.0MB |  |  | 0.61s, 389MB / 385MB |  | less memory |
| batch: 10 pictures to 1536 wide | 0.67s, 23.0MB / 30.4MB | vipsthumbnail: 1.30s, 103MB / 53.4MB | 0.54s, 142MB / 133MB | 2.65s, 144MB / 139MB |  | less memory |
| batch -jobs 1 | 1.66s, 14.9MB / 21.1MB |  |  |  |  | this package only |

Where the tools do not do the same work:

- `in_pyr.tif`: `vipsthumbnail` always reads a pyramid from its nearest level; the row below it is this package doing the same (`-fast-shrink`).
- `in.svg`: another renderer (librsvg); across series the working set here measured 38–49MB against librsvg's 40MB until December 2026, when the shapes of a gradient came to share its table and outlines to be kept in half the bytes: 26MB.
- `icns standard sizes`: the PNG images at level 9, the smallest (1.9MB against Pillow's 2.3MB); with `-png-level 7` 0.36s for 2.08MB.
- `png level 9`: libvips', sharp's and Pillow's level 9 is zlib's; here a near-optimal parse with each row's filter tried against the rows before it, for a file 28% smaller than libvips' and 8% smaller than Pillow's (which filters). Level 7, the default, is in the first table.
- `flip`, `rotate 180`: libvips holds the decoded image (99MB); here it goes through a temporary file, within the 64MB limit.
- `GIF to APNG`: Pillow writes each frame whole; here each frame is the smallest of several ways of writing it, for a file 43% smaller.
- `GIF lossy 24`: the same number is not the same loss (see Quality: 24 here loses more than gifsicle's 200, SSIMULACRA2 60.3 against 70.5), and gifsicle keeps frames as 8-bit indexes without true-colour work; `GIF effort 1, frame delay 50`: gifsicle's `--delay` rewrites the delays without decoding the frames.
- `stats`: libvips' `stats` gives each channel's extremes, sums and deviation only; sharp's `stats()`, which also gives the entropy, the sharpness and the dominant colour, as here, takes 0.53s.
- `text image, wrapped`: sharp's text has no background (one channel and alpha); here it is on white.

## Features

What each reads (R) and writes (W). libvips is the build above (its other loaders are optional and absent from it); Pillow's list is what `Image.OPEN` and `Image.SAVE` hold.

| Format | goimgtools | libvips / sharp | Pillow |
|---|---|---|---|
| JPEG, PNG, WebP, GIF, TIFF | R W | R W | R W |
| Animation | GIF, WebP and PNG (APNG), R W | GIF and WebP, R W (no APNG) | GIF, WebP, APNG, R W |
| BMP, ICO, ICNS, TGA, QOI | R W | — | R W |
| PNM (PBM, PGM, PPM, PAM, PFM) | R W | — | R W |
| PSD, PSB | R | — | R (PSD) |
| CUR, MPO (the first picture) | R | — | R; MPO W |
| SVG | R (its own renderer) | R (librsvg) | — |
| PDF | W | — (optional) | W |
| Tiles for a zooming viewer (Deep Zoom, Zoomify, Google) | W | W | — |
| AVIF, HEIC | — | R W | AVIF R W |
| JPEG XL | — | — (optional) | — |
| JPEG 2000 | — | — (optional) | R W |
| TIFF: every kind read; tiles and pyramids written | R W (read: classic and BigTIFF, strips and tiles, pyramids' first level; greys and palettes of 1, 2, 4, 8 and 16 bits, grey with alpha, RGB with and without alpha, CMYK, Lab, floats; LZW, Deflate, PackBits, CCITT, JPEG, zstd, WebP) | R W (the Windows build without zstd) | R W (no tiles written; the Windows build without zstd; float RGB and float Lab not read) |
| DDS, PCX, SGI, XBM | R | — | R W |
| XPM, FITS | R (XPM with `None` and colour names, FITS with its byte order and BZERO, which Pillow 12.1.1 gets wrong) | — | R |
| DIB, FLI, IM, MSP, SPIDER, BLP, DCX, FTEX, GBR, IMT, MCIDAS, PCD, PIXAR, SUN, WMF, EPS | — (a `.dib` file that is a whole BMP is read as one) | — | R (some W) |
| UltraHDR (a JPEG with a gain map) | R (the picture alone) | R W | R (the picture alone) |

| Capability | goimgtools | libvips / sharp | Pillow |
|---|---|---|---|
| Operations | All of sharp's (resize with its kernels and fits, extract, extend, trim, composite with every blend mode, rotate, affine, flip, flop, sharpen, median, blur, dilate, erode, flatten, unflatten, gamma, negate, normalise, CLAHE, convolve, threshold, boolean, linear, recomb, modulate, tint, greyscale, channels), to its pixels with `MethodLibvips`; Pillow's `ImageOps`, `ImageEnhance`, `ImageFilter` kernels and `transform`, to its pixels | Its own | Its own |
| Missing operations | Expressions over pixels (`ImageMath`); output in CMYK or Lab; 16 bits kept through every step (through the default resize alone) | | |
| Metadata | EXIF read and parsed, kept, or text fields set; XMP read and kept; IPTC read and kept (JPEG, TIFF); ICC kept, removed, converted to sRGB or to an RGB profile; resolution | EXIF, XMP, ICC and IPTC kept; EXIF fields, XMP and ICC set | EXIF read and written tag by tag, XMP read, IPTC read, ICC |
| Text | Fonts tried in order, shaping by the font's tables (HarfBuzz's port), right-to-left, wrapping, alignment, outline, shadow, colour emoji (COLR version 0, bitmaps). No vertical lines, no choice of font features, no markup | Pango: fonts by fallback, shaping, right-to-left, wrapping, alignment, justification, markup; no outline or shadow | FreeType and Raqm: one font at a time, shaping, font features, vertical lines, variable fonts, outline; lines broken by the caller |
| Watermarks | Pictures and text, tiled, turned, by opacity and blend; an invisible mark that survives recompression, read back with a key | Composite | Paste |
| SVG | 1,327 of resvg's 1,801 tests (1,303 of the 1,414 without text) | librsvg: 1,099 (1,073) | — |
| Memory limit, streaming | A limit for one image (64MB by default), rows streamed, what does not fit in temporary files | Streams where the operations allow, no limit | Whole images in memory |
| Fingerprints, placeholders, checks | Perceptual hash, BlurHash, ThumbHash, SSIM, statistics, damaged-file check | Statistics | Statistics |

## Behind

| What | The gap, measured | Standing |
|---|---|---|
| PNG encoding time | On one thread 22% more time than libpng's (libvips, `filter=all`) for a file 0.8% smaller: 1.66s against 1.37s, the CPU time the same (1.66s against 1.64s: libvips writes on a thread of its own). On four threads ahead: 0.64s against 1.10s (libvips' unfiltered file) | Left: the time is the Deflate coder's, a Go port of libdeflate's lazy parser that takes this picture at about 60MB a second whatever the depth of its search (depths of 16, 35, 50 and 100 measured in November: 1.77s to 1.81s, the files within 0.02% of each other). Level 6 takes as long as libpng's `filter=all` (1.39s) for a file 3% larger, level 4 less (1.15s) |
| Blur | On one thread 0.28s against libvips' 0.15s (0.19s of CPU: libvips decodes and encodes on other cores even when told to use one); on four threads level, 0.12s. `Blur` with `MethodLibvips` here, libvips' kernel to the byte, takes 0.24s (0.11s on four threads) | Left: decoding and encoding the JPEG alone take 0.16s on one core here, so one thread cannot reach 0.15s; libvips does that part on other cores |
| Rotation by 90°, flips, rotation by 180° | rotation by 90° 0.24s against 0.17s (0.17s against 0.17s on four threads); flip 0.22s against 0.17s, rotation by 180° 0.23s against 0.20s; each through a temporary file of 46MB | The gap narrowed, the rest left, by design: libvips holds the image in memory (97–99MB); here it is turned through a store that may be a file, in 10–13MB. Since December 2026 the store is written from its start to its end, in blocks as the image is read (a flip and a rotation by 180° wrote it row by row from its last row backwards: 0.40s and 0.42s), and the buffer that collects the rows is 256KB instead of 4MB (9.7MB instead of 14.8MB, the time the same); a quarter turn transposes the strips of the source straight into the block it writes instead of copying them first (2MB less, 0.28s instead of 0.32s), eight rows at a time with AVX2 (0.27s). Faster takes larger blocks: 0.26s with blocks of 4MB, and the memory back at 14.5MB. Since 0.5 a 4:2:0 JPEG with even sides that is only turned is turned as its own samples, in 2×2 blocks, not as RGB: the store is half the size (46MB, was 92MB) and a quarter turn takes 0.24s |
| Rotation by other angles, transforms | 0.50s against 0.43s on one thread, 0.30s against 0.21s on four. As Pillow there is no gap left: `Rotate` with `MethodPillow` (bicubic) 0.85s against Pillow's 1.33s, `Transform` (perspective) 0.43s against 0.76s | Left, by design: the source is kept in working storage in tiles of 32 pixels and read back through a small cache, so the rotation takes 14MB where libvips holds the decoded image (98MB) and Pillow 376MB. The tiles share the pixels at their edges, so that those around a point are always in one. Two tiles that follow each other are read at once where the turn makes use of both; more at a time were up to ten times slower at steep angles, and larger tiles would buy time with memory |
| Animated GIF resized | At the default effort 0.46s against gifsicle's 0.32s (0.47s with its Lanczos method and `-O3`); at `Effort: 1` 0.22s, less than gifsicle's, and the file is still a third smaller (925KB against 1.35MB). Memory is about 1MB more than gifsicle's (17.9MB against 19.0–19.1MB): 7MB is the program itself; the rest is what is in use while the frames are read (the picture the reader builds, the colour counts) and what Go's collector lets the heap grow by before it collects | Time closed with `GIFOptions.Effort`. Memory: since December 2026 the part of the colour counts for translucent pixels (1.2MB) is made only when one comes, and the picture built is given back once the frames are read, 1.5MB off the peak. The picture built, the frame before and the current one are in temporary files, read and written 64KB at a time, which costs hardly any time (another 2MB off here, 4 to 6MB for the animations below). The rest left: collecting sooner (GOGC=25) costs the tasks that stream 1 to 2MB each; gifsicle keeps frames as 8-bit indexes and does no true-colour work |
| Animated GIF written (`GIF lossy 24`, `GIF effort 1` above) | 17.4–18.0MB against gifsicle's 16MB and 11MB, 81MB to temporary files | Left: the frames are kept for a second pass (one palette for all, the smallest way of writing each), in the temporary file; gifsicle keeps 8-bit indexes and does no true-colour work (`--delay` does not decode the frames at all). Since December 2026 the three ways of writing a frame with a palette of its own are worked out as they are used, not each kept as a whole frame (3MB less); with the two changes of the row above that is about 2.5MB off the peak, and the allocations together came down from 22–23MB to 14–15MB. The rest of the peak is the program (7MB) and what Go's collector lets the heap grow by |
| PNG at level 9 (and the images of ICO and ICNS) | 12.4s for the 6000×4000 test picture, where zlib's level 9 takes 1.4–3.6s, for a file 7–28% smaller | Left, by design: the time is the search for the smallest file (see [Compression](compression.md)), the filter of each row tried five ways and each block parsed up to ten times (oxipng 8.0 `-o max` takes 54.1s and 616MB on one thread, for a file 0.6% larger); the default, level 7, takes 1.66s. ICO and ICNS keep level 9 by default, their images being small; with `CompressionLevel` (`-png-level`) 7 an ICNS of the standard sizes takes 0.36s against Pillow's 0.43s, its file still 11% smaller |
| Temporary files | Lossy WebP 42MB, lossless WebP 94MB, turns and flips 46MB, for the 24 megapixel test picture; the animation of 18 frames of 768×512 34 to 112MB | Left, by design: these need the whole picture before they write, and 46MB of samples (92MB of pixels, where the picture is not a 4:2:0 JPEG that is only turned) do not fit what the 64MB limit leaves for them. With a larger `MemoryLimit` the turns and flips hold the picture in memory instead (`-mem 2048`: no file, 56.6MB); the WebP encoders write theirs whatever the limit. Tiles, BMP and TIFF in strips or tiles (a pyramid's smaller levels aside) write none |
| `stats` against libvips | 0.20s against 0.13s | Not like for like: libvips' `stats` gives each channel's extremes, sums and deviation; sharp's `stats()`, the same figures as here (entropy, sharpness, dominant colour), takes 0.53s |
| GIF to APNG, APNG to GIF | 1.18s and 0.96s against Pillow's 0.67s and 0.61s | Left: each frame is coded in several ways and the smallest kept, for an APNG 43% smaller than Pillow's; ways whose data would be that of one already tried, or that are already larger than the best, are not coded |
| JPEG against jpegli by butteraugli | 3.2 points more file at equal butteraugli (4.0 points less at equal SSIMULACRA2) | Left: the two measures pull apart, and this encoder is tuned by SSIMULACRA2, by which it is ahead; the gap by butteraugli is jpegli's own method (quantization adapted block by block to butteraugli's model) |
| Writing DDS, PCX, SGI, XBM, XPM and FITS; DIB | Read but not written (Pillow writes DDS, PCX, SGI and XBM); DIB not read | Left, on purpose: nothing new is saved in PCX, SGI, XBM or XPM, and a DDS for a game is made by a texture tool, with mip levels and a block coder of its own. DIB (a BMP without its file header) has no signature to know it by |
| JPEG 2000 | Not read | Left: a codec of its own (wavelets and the EBCOT coder). Of the others only Pillow has it (through OpenJPEG); libvips' Windows build and sharp do not |
| Text: vertical lines, font features, variable fonts, COLR version 1 in `Text()` | Not in `Text()`; the SVG renderer draws all three (vertical lines, variable fonts, COLR version 1), so an SVG `<text>` gives them today. Font features (`font-feature-settings`) are in neither | Left: `Text()` lays out and draws through one path whose pixels are pinned (wrapping, alignment, outline, shadow), which would have to be rebuilt on the SVG text engine |
| `ImageMath`; CMYK and Lab output; 16 bits through every step | Not there | Left. `ImageMath`: in Go the expression is a function, which `Pipe` and `pipeline.Map` run over every strip within the same memory (`Linear`, `Recomb` and `Boolean` are the usual arithmetic). CMYK and Lab output need the output tables of a profile and a rendering intent, and the colour management here reads profiles in the input direction only. 16 bits through every step: the operations work on 8-bit strips, and widening them doubles what each holds for input that is nearly always 8-bit; the default resize and conversion between formats keep 16 bits |
| AVIF, HEIC, JPEG XL | Not read or written | Left out on purpose: their codecs, translated to Go, took far more memory to build and to run than this package allows itself; they were removed on 21 November 2026 |
| FLI, IM, MSP, SPIDER, BLP, DCX, FTEX, GBR, IMT, MCIDAS, PCD, PIXAR, SUN, WMF, EPS | Not read | Left: formats of the 1980s and 1990s that are met next to never; WMF and EPS need an interpreter of their own |
| PDF read | Not there | Left: it takes a PDF interpreter; libvips and Pillow do not have one either without Poppler or PDFium |

The scripts that made these numbers are in [`tests/compare`](../tests/compare).
