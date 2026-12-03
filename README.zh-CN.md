# goimgtools

| 缩放至 1536 以内 + 白底 + 水印（单线程） | goimgtools | 标准库（整图解码） |
|---|---|---|
| JPEG 6000×4000（2400 万像素）进程峰值内存 | **9.9MB** | 243MB |
| PNG 6900×9200（6300 万像素，含透明通道）进程峰值内存 | **10.4MB** | 588MB |
| JPEG 6000×4000 耗时 | **0.17s** | 0.85s |
| PNG 6900×9200 耗时 | **1.63s** | 3.10s |

goimgtools 是纯 Go 实现的流式图像处理库与命令行工具。图像以若干行组成的条带在处理链中逐段流动，不整体解码到内存，内存占用与图像尺寸基本无关，处理速度也优于整图解码。

注：峰值内存包含 Go 运行时约 5.4MB 的基础占用；测试环境与完整数据见[性能与基准测试](docs/zh-CN/performance.md)。

[![Go Reference](https://pkg.go.dev/badge/github.com/whhhh1500/goimgtools.svg)](https://pkg.go.dev/github.com/whhhh1500/goimgtools)
[![test](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml/badge.svg)](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml)

[English](README.md) | 中文

## 特性

- **内存有界**：默认上限 64MB，可通过 `MemoryLimit` 配置。依赖全图的步骤（旋转、减色、从流读取的渐进式 JPEG 等）在暂存数据超出配额时转存临时文件；所有随图像尺寸增长的缓冲均计入上限，超限时返回 `ErrMemoryLimit`。适用于内存受限的服务器、容器以及高并发图像服务。
- **图像操作**：缩放（10 种插值核、5 种适配模式）、裁剪、任意角度旋转、仿射、透视与四边形变换、翻转、去边与扩边、铺底色、灰度化、色彩调整、反色、线性色阶、伽马、二值化、着色、明度拉伸、自动对比度、直方图均衡、色调分离、曝光反转、Pillow 的四种增强（色彩、对比度、亮度、锐度）与内置滤镜（浮雕、轮廓、找边、边缘增强等）、局部对比度增强（CLAHE）、高斯模糊与方框模糊、锐化（含反锐化掩模）、中值与排序滤波、膨胀与腐蚀、自定义卷积核、通道重组（recomb）、白色转透明（unflatten）、通道提取、智能裁剪（熵、注意力）；图片与文字水印（九宫格定位、按比例缩放、旋转、平铺、不透明度）；文字渲染（逐字字体回退、按字体表格整形（印度系文字、泰文、阿拉伯文等需连写、重排或叠放的文种）、按 Unicode 双向算法排列从右向左的文字、彩色表情、描边、阴影）；画图（圆角矩形、椭圆与圆、多边形、线，带抗锯齿的填充与描边，同 Pillow 的 ImageDraw 而边缘平滑）；空白画布；多图拼成网格（sharp 的 join）。
- **隐形水印**：`InvisibleWatermark` 藏入至多 32 个字节（用户 ID、订单号等），用 `inspect.ReadWatermark` 与密钥读回，不需要原图：盲水印经得起重新保存、缩放、裁剪、旋转、调亮度与对比度、截图；防泄露水印还经得起对着屏幕拍照；强度与密度可调（见[隐形水印](docs/zh-CN/watermark.md)）。
- **格式**：JPEG、PNG、WebP（有损、无损）、GIF、BMP、TIFF、ICO、ICNS、QOI、TGA、Netpbm（PBM、PGM、PPM、PAM、PFM）的读写，PDF 的写出，SVG 的渲染，Photoshop 的 PSD 与 PSB 的读取（合成图），以及 PCX、SGI、XBM、XPM、DDS、FITS 的读取；GIF、WebP 与 PNG 动画（APNG）可输出为 GIF、WebP 或 PNG 动画；默认保留 ICC 色彩配置（矩阵、查找表与灰度配置；CMYK 图像按其配置转换为 sRGB），可转换至 sRGB；保留或设置分辨率（DPI）；EXIF 与 XMP 可选保留。
- **压缩**：JPEG 霍夫曼表优化、按 mozjpeg 方法搜索扫描方案的渐进式编码、网格量化，以及 mozjpeg 或 jpegli 的量化表（用 jpegli 的表时，14 张图上同等 SSIMULACRA2 下比 mozjpeg 默认设置小 16%）、mozjpeg 的过冲去振铃（与 sharp 字节相同；截图 50 档相当于不开时的 75 档）；PNG 自适应调色板减色，以及无损 PNG 8–9 级：每行滤波逐一试过（oxipng 的 Brute），并用 libdeflate「接近最优解析」的移植压缩、像 zopfli 那样按代价分块（17 张图上比 oxipng `-o max` 小 0.9%，耗时不到其一半），和 10 级：每行用各滤波真实压缩后选取，再用 Zopfli 的移植多核压缩（同样 17 张图上比 ECT `-9` 小 0.23%）；有损 WebP 空间噪声整形、sharp YUV、网格量化、按测量选取环路滤波强度、色度误差扩散（14 张图上，同等 SSIMULACRA2 下比 libwebp 默认设置小 6.7%，比其最好设置小 1.3%），无损 WebP 按穿过像素的最便宜路径选匹配（17 张图上比 libwebp 最慢的设置小 5.1%，耗时约为其四分之一），以及同 libwebp 的近无损 WebP（照片比无损小 37%；23 张图上比 cwebp 的小 7.3%）；按目标文件大小或目标 SSIM（看起来不变的最小文件）自动选择质量；GIF 与 WebP 动画帧间差分存储、GIF 有损 LZW（13 段 GIF 动画转有损 WebP：同等 SSIMULACRA2 下比 libwebp 动画编码器的最佳有损设置小 26%，同等 PSNR 下小 11%）。
- **与 Pillow、sharp 相同的像素**：JPEG 解码结果与 libjpeg-turbo 相同，编码也与 libjpeg-turbo 相同（即 sharp 与 Pillow 写出的字节），许多操作与 Pillow 或 sharp 的结果逐字节一致：缩放（`MethodLibvips` 同 sharp，含解码时缩小的 JPEG 与 WebP；`MethodPillow` 同 Pillow，含 `thumbnail`）、Pillow 的 ImageOps、ImageEnhance 与 ImageFilter（含 `BoxBlur`）、模糊（两种算法）、瓦片金字塔（sharp 的 `tile`：Deep Zoom、Google 地图、IIIF、Zoomify）、任意角度旋转（同 sharp 或同 Pillow）、仿射变换（同 sharp，或 Pillow 的 `transform`，含透视）、去边、灰度化、二值化、反色、线性色阶、通道重组、白色转透明、中值与排序滤波、膨胀与腐蚀、卷积、CLAHE、加透明通道等（见[一致性与对比](docs/zh-CN/compatibility.md)）。
- **并行**：`Threads(n)` 启用多核处理，输出与单线程逐字节一致。
- **健壮性**：运行期 panic 转为错误返回；输入与输出像素数设有上限；支持 `context` 取消；持续进行模糊测试。
- **可扩展**：支持自定义操作、输入源、文件格式与插值滤镜；按名称注册操作；通过钩子改写内置行为；可构建包含自定义操作的命令行程序。
- **纯 Go**：不依赖 cgo；依赖仅有 `golang.org/x/image`，以及字体解析与 Unicode 双向类别所需的 `x/text`、检测处理器指令集的 `x/sys`、文字整形用的 `github.com/go-text/typesetting`（HarfBuzz 整形器的 Go 移植）。

## 安装

```bash
go get github.com/whhhh1500/goimgtools
```

命令行工具：

```bash
go install github.com/whhhh1500/goimgtools/cmd/goimgtools@latest
```

需要 Go 1.26 及以上版本。Go 1.27 重写了标准库的 `compress/flate`，因此两者在 1 至 6 级生成的 PNG 文件字节不同（像素相同；默认的 7 级以及 8、9 级不用它）；本文档中的实测数据均使用 Go 1.27。

## 快速开始

API 采用与 [sharp](https://sharp.pixelplumbing.com/) 类似的链式调用：打开输入、追加操作、选择输出格式、写出。操作按调用顺序执行，错误由最终的写出方法统一返回。

```go
err := goimgtools.Open("in.jpg").
    AutoOrient().                          // 按 EXIF 方向校正
    Resize(1536, 0).                       // 宽 1536，高按比例
    Flatten(color.White).                  // 透明区域铺白底
    Composite(goimgtools.Open("logo.png"), goimgtools.CompositeOptions{
        Gravity: goimgtools.SouthEast, Left: -24, Top: -24, // 右下角，边距 24 像素
    }).
    JPEG(goimgtools.JPEGOptions{Quality: 85}).
    ToFile("out.jpg")
```

命令行：

```bash
goimgtools -rotate auto -resize 1536x1536 -no-enlarge -flatten white -watermark logo.png -quality 85 in.jpg out.jpg
```

```bash
goimgtools batch -resize 1920x1920 -no-enlarge -quality 80 -format jpeg in_dir out_dir
```

## 文档

| 文档 | 内容 |
|---|---|
| [用法](docs/zh-CN/usage.md) | 输入、操作、输出、元数据与资源控制；服务端使用（错误分类、取消、并发）；水印；文字；图像检查工具 |
| [隐形水印](docs/zh-CN/watermark.md) | 在图像中藏入标记并读回：两种水印、设置、原理、实测 |
| [压缩](docs/zh-CN/compression.md) | JPEG、PNG、WebP 与 GIF 动画的压缩方法及实测数据 |
| [命令行](docs/zh-CN/cli.md) | 全部选项与目录批处理 |
| [扩展](docs/zh-CN/extending.md) | 自定义操作、输入与格式，按名称注册操作，钩子，自定义命令行程序 |
| [性能与基准测试](docs/zh-CN/performance.md) | 内存控制机制、多核并行、实测数据与复测方法 |
| [与其他工具的对比](docs/zh-CN/comparison.md) | 每项能力对照该项最强的工具（libvips、sharp、Pillow、cwebp、mozjpeg、jpegli、gifsicle）：时间、内存、画质与功能的实测；落后的项及原因 |
| [一致性与对比](docs/zh-CN/compatibility.md) | 与标准库、Pillow、sharp 逐字节一致的范围、有意的差异、与 libwebp 的对比 |
| [测试](docs/zh-CN/testing.md) | 测试方法、已验证平台、模糊测试 |
| [变更记录](docs/zh-CN/CHANGELOG.md) | 各版本的变更 |
| [API 参考](https://pkg.go.dev/github.com/whhhh1500/goimgtools) | 全部类型与方法（英文） |

## 支持的格式

| 格式 | 读 | 写 | 读取方式 |
|---|---|---|---|
| PNG | ✓（APNG：默认图像，使用 `Animated()` 时为每一帧） | ✓（使用 `Animated()` 时写 APNG） | 逐行流式解码；隔行（Adam7）图像先将各遍扫描写入暂存区，再按行输出 |
| JPEG | ✓ | ✓ | 基线式逐行流式解码；渐进式将 DCT 系数写入暂存区，末次扫描完成后按行重建 |
| WebP | ✓（动画：第一帧） | ✓（有损、无损、动画） | 有损按宏块行流式解码；无损仅保留格式规定的最大回溯窗口（约 4.2MB） |
| GIF | ✓（含动画） | ✓（含动画） | 逐行流式解码；隔行处理方式同 PNG |
| BMP | ✓ | ✓ | 按文件偏移逐行读取 |
| TIFF | ✓ | ✓ | 逐行流式解压；可读写 JPEG 压缩的 TIFF（libtiff、libvips、sharp 的写法）；可读 BigTIFF、CMYK、Lab、浮点样本，以及 zstd 与 WebP 压缩；可写瓦片与金字塔 |
| ICO | ✓（含 CUR：取最大的一张，同样大的取颜色最多的） | ✓（一个或多个尺寸，以 PNG 存） | 取最大的一张：PNG 项流式解码，位图项（至多 256×256）整张解码；多尺寸时把图存入工作存储，逐个尺寸缩放 |
| ICNS | ✓（最大的一张：PNG，或旧式行程编码的） | ✓（标准尺寸的正方形 PNG，同 iconutil 的写法） | PNG 图流式解码 |
| PSD、PSB | ✓（合成图：各种颜色模式，1 到 32 位，带透明） | — | 逐条读取，每个通道从其存储位置读 |
| PCX、SGI、XBM、XPM、DDS、FITS | ✓（PCX：各种位深与调色板；SGI：8 位与 16 位，带透明；XBM 与 XPM 按 X11 的读法；DDS：顶层图像，未压缩或 BC1 到 BC5 与 BC7；FITS：第一幅图像，整数与浮点） | — | 逐条读取：自下而上存放的行就地读，块压缩的一次一行块，文本格式经小缓冲读 |
| QOI | ✓ | ✓（与 Pillow 逐字节相同，标为 sRGB） | 读写都流式 |
| TGA | ✓（调色板、15 到 32 位真彩、灰度；压缩或不压缩；任意角起始；TGA 2.0 的 alpha 属性） | ✓（RLE 压缩，除带透明的调色板外与 Pillow 逐字节相同） | 未压缩按文件偏移读行；压缩的流式读取（自下而上的经工作存储） |
| SVG | ✓（渲染：形状、路径、变换、填充与描边（虚线、连接、端点）、渐变、不透明度、CSS、use 与 symbol、剪切路径、蒙版、图案、标记、滤镜（全部原语：模糊、投影、光照、湍流、置换等）、用已安装字体的文字（整形、从右向左、竖排、可变字体、COLR 第 0 与第 1 版及位图的彩色表情）、内嵌图片；按缩放要求的尺寸直接渲染） | — | 场景只构建一次，逐条带渲染 |
| PDF | — | ✓（一页，或用 `Pages` 每张图一页，页面大小按图像分辨率；无损（JPEG 原样放入）或按质量存 JPEG；透明作软蒙版；带颜色配置） | 边读图像边写出 |
| Netpbm（PBM、PGM、PPM、PAM、PFM） | ✓（文本或二进制，任意最大值，按 Pillow 的方式缩放；PAM 带透明） | ✓（PGM 或 PPM，与 Pillow 逐字节相同） | 按文件偏移读行 |

暂存区数据不超过内存上限的 1/8（默认 8MB）时驻留内存，超出部分写入临时文件，用后删除。WebP 编码器例外：它为大图暂存的数据不论上限多大都直接写入临时文件。

## 限制

- 不支持 HEIC、AVIF 与 JPEG XL。这几种格式的编解码器（Kvazaar 与 gen2brain/h265、aom 与 dav1d、libjxl）曾以独立模块的形式转写为 Go 试过，所占内存远超本库对自己的要求：编一张 1200 万像素的照片要几百 MB（cjxl 本身开流式也要 196 至 268MB），编译要几 GB。0.2.0 的 `heic` 与 `avif` 模块不再维护。需要时可用 `RegisterFormat` 从外部加入格式（见[扩展](docs/zh-CN/extending.md)）。
- JPEG 解码中的熵解码为顺序过程（自 `Threads(5)` 起反 DCT 与色彩换算交给其他核心）；多线程下它是 JPEG 解码最慢的环节。
- 自定义的逐像素调整（`Curves` 等色阶操作之外）可用 `Pixels` 以数行代码实现（参见[扩展](docs/zh-CN/extending.md)中的灰度示例），依赖邻域像素的滤镜可实现为 `Pipe` 环节或 `Convolve` 卷积核。
- 静态 GIF、BMP 编码为单线程（压缩 TIFF 的各条带或瓦片交给其他核心压缩）；无损 WebP 的最优解析（找到匹配之后的部分）与第二遍为顺序过程，八线程时截图与图画约快一倍，照片快 1.5 倍。
- JPEG 网格量化按标准霍夫曼表估算码长（mozjpeg 先统计全图再用优化后的表估算）：本库按条带流式处理，不为此保存整图系数。
- `MaxFileSize` 支持 JPEG、有损与近无损 WebP、PNG、GIF 与 JPEG 压缩的 TIFF（以及提供 `Quality` 的注册格式），不支持无损 WebP、BMP、其他 TIFF 与动画。

## 版本

API 在 0.1.0 之后定型过一次（当时改了几个名字，见[变更记录](docs/zh-CN/CHANGELOG.md)的“从 0.1.0 升级”）。此后各版本只增加 API：已导出的内容不删除、不改名、不改签名，每次推送都用 `apidiff` 核对；基础接口的签名、其选项与结果结构体的字段、各常量的值还由 `tests/api_lock_test.go` 在编译期写死。输出可能因更准确而变化（如 JPEG 文件改为 libjpeg-turbo 的字节），此类变化列在[变更记录](docs/zh-CN/CHANGELOG.md)的“升级”一节。由使用者实现的接口（`Operation`、`pipeline.Source`）不再增加方法，新能力以可选接口提供。某个版本加的隐形水印，之后的每个版本都能读出（`tests/watermark_compat_test.go` 读取 0.2.0 加的水印）。必须破坏 API 的版本将升主版本号。

## 参与贡献

欢迎提交 Issue 与 Pull Request，详见[贡献指南](.github/CONTRIBUTING.md)。

## 许可

本项目采用 MIT 许可（[LICENSE](LICENSE)）。改写自 Go 标准库、`golang.org/x/image` 与 `golang.org/x/text` 的代码沿用其 BSD 许可（[licenses/LICENSE-GO](licenses/LICENSE-GO)）；移植自 libjpeg-turbo 的部分（JPEG 解码的反 DCT 与上采样，编码的正 DCT、颜色转换与下采样）及移植自 mozjpeg 的网格量化沿用其许可（[licenses/LICENSE-LIBJPEG-TURBO](licenses/LICENSE-LIBJPEG-TURBO)）；移植自 Pillow 的模糊与反锐化掩模沿用其 MIT-CMU 许可（[licenses/LICENSE-PILLOW](licenses/LICENSE-PILLOW)）；移植自 libwebp 的有损 WebP 编码部分与 WebP 解码的颜色换算沿用其 BSD 许可及专利授权（[licenses/LICENSE-LIBWEBP](licenses/LICENSE-LIBWEBP)）；依 jpegli 生成的 JPEG 量化表沿用其 BSD 许可（[licenses/LICENSE-JPEGLI](licenses/LICENSE-JPEGLI)）；移植自 libdeflate 的 DEFLATE 压缩器沿用其 MIT 许可（[licenses/LICENSE-LIBDEFLATE](licenses/LICENSE-LIBDEFLATE)），其中参照 zopfli 的分块沿用 Apache 2.0 许可（[licenses/LICENSE-ZOPFLI](licenses/LICENSE-ZOPFLI)），参照 oxipng 的 PNG 行滤波搜索沿用其 MIT 许可（[licenses/LICENSE-OXIPNG](licenses/LICENSE-OXIPNG)）。各文件的来源详见 [licenses/THIRD-PARTY.md](licenses/THIRD-PARTY.md)。
