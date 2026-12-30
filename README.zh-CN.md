# goimgtools

流式的 Go 图像处理。图像在操作链中每次只流过几行，从不整张解码，所以不论图多大，内存都只有几 MB。提供与 [sharp](https://sharp.pixelplumbing.com/) 类似的链式 API 和一个命令行工具，纯 Go 实现，不依赖 cgo。

[![Go Reference](https://pkg.go.dev/badge/github.com/whhhh1500/goimgtools.svg)](https://pkg.go.dev/github.com/whhhh1500/goimgtools)
[![test](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml/badge.svg)](https://github.com/whhhh1500/goimgtools/actions/workflows/test.yml)

[English](README.md) | 中文

## 为什么用 goimgtools

把图片缩放到 1536×1536 以内、铺白底、加水印，单线程：

| | goimgtools | 标准库（整图解码） |
|---|---|---|
| JPEG 6000×4000（2400 万像素）进程峰值内存 | **9.9MB** | 243MB |
| PNG 6900×9200（6300 万像素，含透明通道）进程峰值内存 | **10.4MB** | 588MB |
| JPEG 6000×4000 耗时 | **0.17s** | 0.85s |
| PNG 6900×9200 耗时 | **1.63s** | 3.10s |

峰值内存包含 Go 运行时约 5.4MB 的基础占用；测试环境与完整数据见[性能与基准测试](docs/zh-CN/performance.md)。

- **内存有界。** 默认最多 64MB（`MemoryLimit`）。所有随图像增大的缓冲都计入上限；需要整张图的步骤（旋转、减色、从流读取的渐进式 JPEG）超出配额的部分写入临时文件，放不下时返回 `ErrMemoryLimit`，而不是多占内存。适合容器和繁忙的图像服务。
- **与 sharp、Pillow 相同的像素。** JPEG 的解码与编码同 libjpeg-turbo，缩放、旋转、模糊等许多操作与 sharp 或 Pillow 的结果逐字节相同（见[一致性与对比](docs/zh-CN/compatibility.md)）。
- **文件小。** 编码器采用 mozjpeg、jpegli、libdeflate、Zopfli、oxipng 与 libwebp 的方法，并与它们实测对比（见[压缩](#压缩)）。
- **多核，输出不变。** `Threads(n)` 把工作分给 n 个核心，输出与单线程逐字节相同。
- **可放心处理不受控的文件。** panic 转为错误返回，输入与输出的像素数有上限，支持 `context` 取消，持续进行模糊测试。
- **可扩展。** 可自定义操作、输入、文件格式与插值滤镜；可按名称注册操作；可用钩子包住内置步骤；可构建带自定义操作的命令行程序。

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

打开输入、追加操作、选择输出、写出。操作按调用顺序执行，任何一步的错误都由最后的写出方法返回。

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

同样的处理用命令行完成，以及处理整个目录：

```bash
goimgtools -rotate auto -resize 1536x1536 -no-enlarge -flatten white -watermark logo.png -quality 85 in.jpg out.jpg
goimgtools batch -resize 1920x1920 -no-enlarge -quality 80 -format jpeg in_dir out_dir
```

## 能做什么

| | |
|---|---|
| 尺寸与形状 | 缩放（10 种插值核、5 种适配模式、按熵或注意力智能裁剪）、裁剪、去边、扩边、翻转、任意角度旋转、仿射、透视与四边形变换、瓦片金字塔（Deep Zoom、Google 地图、IIIF、Zoomify） |
| 颜色与色阶 | 灰度化、色彩调整、反色、线性色阶、伽马、二值化、着色、明度拉伸、自动对比度、直方图均衡、色调分离、曝光反转、曲线、3D 颜色查找表（`.cube`）、通道重组（recomb）、局部对比度增强（CLAHE） |
| 滤镜 | 高斯模糊与方框模糊、锐化（含反锐化掩模）、中值与排序滤波、膨胀与腐蚀、自定义卷积核、Pillow 的四种增强（色彩、对比度、亮度、锐度）与内置滤镜（浮雕、轮廓、找边等） |
| 通道 | 铺底色、白色转透明、加或去透明通道、提取与合并通道、图像之间与通道之间的布尔运算 |
| 合成与画图 | 图片水印（九宫格定位、按比例缩放、旋转、平铺、不透明度、混合模式）、圆角矩形、椭圆、多边形与线（边缘平滑）、填充、空白与噪声画布、多图拼成网格（sharp 的 `join`）、PDF 多页 |
| 文字 | 系统字体或自带字体，逐字回退；按字体表格整形（印度系文字、泰文、阿拉伯文等需连写、重排或叠放的文种），按 Unicode 双向算法排列从右向左的文字，彩色表情，描边，阴影 |
| 隐形水印 | 在图中藏入至多 32 个字节（用户 ID、订单号等），用密钥读回，不需要原图：盲水印经得起重新保存、缩放、裁剪、旋转、调亮度与对比度、截图；防泄露水印还经得起对着屏幕拍照；快速水印约 10 毫秒、2MB 内存即可读出，但经不起缩放与旋转（[隐形水印](docs/zh-CN/watermark.md)） |
| 元数据 | ICC 色彩配置（矩阵、查找表与灰度配置；CMYK 按其配置转为 sRGB）保留，或转为 sRGB 或其他配置；分辨率保留或设置；EXIF、XMP 与 IPTC 按需保留，可设置 EXIF 字段 |
| 动画 | GIF、WebP、PNG（APNG）动画的读写，三者可互转；帧时长与循环次数 |
| 输出目标 | 按目标文件大小（`MaxFileSize`）或「看起来不变」（`MinSSIM`）自动选择质量 |
| 检查 | 不解码读取元数据、检查文件能否完整解码、比较两张图（PSNR、SSIM）、统计（平均色与主要颜色、是否实为灰度或带透明）、感知哈希、BlurHash 与 ThumbHash 占位图、读取 EXIF、XMP 与 IPTC（[用法](docs/zh-CN/usage.md#小工具查看和检查图片)） |

## 格式

| 格式 | 读 | 写 |
|---|---|---|
| JPEG | ✓ | ✓ |
| PNG、APNG | ✓ | ✓ |
| WebP | ✓（动画取第一帧，用 `Animated()` 时取每一帧） | ✓ 有损、无损、近无损、动画 |
| GIF | ✓ 含动画 | ✓ 含动画 |
| TIFF | ✓ 含 BigTIFF、CMYK、Lab、浮点，以及 JPEG、zstd 与 WebP 压缩 | ✓ 含 JPEG 压缩、瓦片与金字塔 |
| BMP、QOI、TGA、Netpbm（PBM、PGM、PPM、PAM、PFM） | ✓ | ✓ |
| ICO、CUR、ICNS | ✓ 取最大的一张 | ✓ ICO 与 ICNS，一个或多个尺寸 |
| PSD、PSB | ✓ 合成图 | — |
| PCX、SGI、XBM、XPM、DDS、FITS | ✓ | — |
| SVG | ✓ 按要求的尺寸渲染 | — |
| PDF | — | ✓ 一页，或用 `Pages` 每张图一页 |

<details>
<summary>各格式如何在不整张解码的情况下读取</summary>

| 格式 | 读取方式 |
|---|---|
| PNG | 逐行流式解码；隔行（Adam7）图像先将各遍扫描写入暂存区，再按行输出。APNG：默认图像，使用 `Animated()` 时为每一帧 |
| JPEG | 基线式逐行流式解码；渐进式将 DCT 系数写入暂存区，末次扫描完成后按行重建 |
| WebP | 有损按宏块行流式解码；无损仅保留格式规定的最大回溯窗口（约 4.2MB） |
| GIF | 逐行流式解码；隔行处理方式同 PNG |
| BMP | 按文件偏移逐行读取 |
| TIFF | 逐行流式解压；JPEG 压缩的 TIFF 按 libtiff、libvips、sharp 的写法 |
| ICO、CUR | 取最大的一张（同样大的取颜色最多的）：PNG 项流式解码，位图项（至多 256×256）整张解码；多个尺寸以 PNG 写出，把图存入工作存储后逐个尺寸缩放 |
| ICNS | 取最大的一张，PNG 或旧式行程编码的，PNG 流式解码；写为标准尺寸的正方形 PNG，同 iconutil 的写法 |
| PSD、PSB | 合成图（各种颜色模式，1 到 32 位，带透明），逐条读取，每个通道从其存储位置读 |
| PCX、SGI、XBM、XPM、DDS、FITS | 逐条读取（PCX：各种位深与调色板；SGI：8 位与 16 位，带透明；XBM 与 XPM 按 X11 的读法；DDS：顶层图像，未压缩或 BC1 到 BC5 与 BC7；FITS：第一幅图像，整数与浮点）：自下而上存放的行就地读，块压缩的一次一行块，文本格式经小缓冲读 |
| QOI | 读写都流式；写出与 Pillow 逐字节相同，标为 sRGB |
| TGA | 调色板、15 到 32 位真彩、灰度，压缩或不压缩，任意角起始，TGA 2.0 的 alpha 属性：未压缩按文件偏移读行，压缩的流式读取（自下而上的经工作存储）；以 RLE 压缩写出，除带透明的调色板外与 Pillow 逐字节相同 |
| SVG | 形状、路径、变换、填充与描边（虚线、连接、端点）、渐变、不透明度、CSS、use 与 symbol、剪切路径、蒙版、图案、标记、滤镜（全部原语）、用已安装字体的文字（整形、从右向左、竖排、可变字体、彩色表情）、内嵌图片：场景只构建一次，逐条带渲染 |
| PDF | 边读图像边写出：页面大小按图像分辨率，无损（JPEG 原样放入）或按质量存 JPEG，透明作软蒙版，带颜色配置 |
| Netpbm | 文本或二进制，任意最大值，按 Pillow 的方式缩放，PAM 带透明：按文件偏移读行；写为 PGM 或 PPM，与 Pillow 逐字节相同 |

暂存区数据不超过内存上限的 1/32（默认 2MB）时驻留内存，超出部分写入临时文件，用后删除（无法建立临时文件时留在内存里，以内存上限为限）。WebP 编码器例外：它为大图暂存的数据不论上限多大都直接写入临时文件。`ToBytes` 收集的结果超过 1MB（或上限的 1/64，取较大者）时也写入临时文件。

</details>

## 压缩

| 格式 | 做法 | 实测 |
|---|---|---|
| JPEG | 霍夫曼表优化、按 mozjpeg 方法搜索扫描方案的渐进式编码、网格量化、mozjpeg 或 jpegli 的量化表、mozjpeg 的过冲去振铃（与 sharp 字节相同） | 用 jpegli 的表时，14 张图上同等 SSIMULACRA2 下比 mozjpeg 默认设置小 16%；去振铃后截图 50 档相当于不开时的 75 档 |
| PNG | 自适应调色板减色；8–9 级每行滤波逐一试过（oxipng 的 Brute），用 libdeflate「接近最优解析」的移植压缩，像 zopfli 那样按代价分块；10 级每行用各滤波真实压缩后选取，再用 Zopfli 的移植多核压缩 | 8–9 级：17 张图上比 oxipng `-o max` 小 0.9%，耗时不到其一半；10 级：同样 17 张图上比 ECT `-9` 小 0.23% |
| 有损 WebP | 空间噪声整形、sharp YUV、网格量化、按测量选取环路滤波强度、色度误差扩散 | 14 张图上，同等 SSIMULACRA2 下比 libwebp 默认设置小 6.7%，比其最好设置小 1.3% |
| 无损 WebP | 按穿过像素的最便宜路径选匹配 | 17 张图上比 libwebp 最慢的设置小 5.1%，耗时约为其四分之一 |
| 近无损 WebP | 同 libwebp | 照片比无损小 37%；23 张图上比 cwebp 的小 7.3% |
| 动画 | 帧间只存变化的部分；GIF 有损 LZW | 13 段 GIF 动画转有损 WebP：同等 SSIMULACRA2 下比 libwebp 动画编码器的最佳有损设置小 26%，同等 PSNR 下小 11% |

方法与实测见[压缩](docs/zh-CN/compression.md)，每项能力与该项最强工具的对比见[与其他工具的对比](docs/zh-CN/comparison.md)。

## 文档

| 文档 | 内容 |
|---|---|
| [用法](docs/zh-CN/usage.md) | 输入、操作、输出、元数据与资源控制；服务端使用（错误分类、取消、并发）；水印；文字；图像检查工具 |
| [隐形水印](docs/zh-CN/watermark.md) | 在图像中藏入标记并读回：三种水印、设置、原理、实测 |
| [压缩](docs/zh-CN/compression.md) | JPEG、PNG、WebP 与 GIF 动画的压缩方法及实测数据 |
| [命令行](docs/zh-CN/cli.md) | 全部选项与目录批处理 |
| [扩展](docs/zh-CN/extending.md) | 自定义操作、输入与格式，按名称注册操作，钩子，自定义命令行程序 |
| [性能与基准测试](docs/zh-CN/performance.md) | 内存控制机制、多核并行、实测数据与复测方法 |
| [与其他工具的对比](docs/zh-CN/comparison.md) | 每项能力对照该项最强的工具（libvips、sharp、Pillow、cwebp、mozjpeg、jpegli、gifsicle）：时间、内存、画质与功能的实测；落后的项及原因 |
| [一致性与对比](docs/zh-CN/compatibility.md) | 与标准库、Pillow、sharp 逐字节一致的范围、有意的差异、与 libwebp 的对比 |
| [测试](docs/zh-CN/testing.md) | 测试方法、已验证平台、模糊测试 |
| [变更记录](docs/zh-CN/CHANGELOG.md) | 各版本的变更 |
| [API 参考](https://pkg.go.dev/github.com/whhhh1500/goimgtools) | 全部类型与方法（英文） |

## 限制

- 不支持 HEIC、AVIF 与 JPEG XL。这几种格式的编解码器（Kvazaar 与 gen2brain/h265、aom 与 dav1d、libjxl）曾以独立模块的形式转写为 Go 试过，所占内存远超本库对自己的要求：编一张 1200 万像素的照片要几百 MB（cjxl 本身开流式也要 196 至 268MB），编译要几 GB。0.2.0 的 `heic` 与 `avif` 模块不再维护。需要时可用 `RegisterFormat` 从外部加入格式（见[扩展](docs/zh-CN/extending.md)）。
- JPEG 解码中的熵解码为顺序过程（自 `Threads(5)` 起反 DCT 与色彩换算交给其他核心）；多线程下它是 JPEG 解码最慢的环节。
- 静态 GIF、BMP 编码为单线程（压缩 TIFF 的各条带或瓦片交给其他核心压缩）；无损 WebP 的最优解析（找到匹配之后的部分）与第二遍为顺序过程，八线程时截图与图画约快一倍，照片快 1.5 倍。
- JPEG 网格量化按标准霍夫曼表估算码长（mozjpeg 先统计全图再用优化后的表估算）：本库按条带流式处理，不为此保存整图系数。
- `MaxFileSize` 支持 JPEG、有损与近无损 WebP、PNG、GIF 与 JPEG 压缩的 TIFF（以及提供 `Quality` 的注册格式），不支持无损 WebP、BMP、其他 TIFF 与动画。

自定义的逐像素调整（`Curves` 等色阶操作之外）可用 `Pixels` 以数行代码实现（参见[扩展](docs/zh-CN/extending.md)中的灰度示例），依赖邻域像素的滤镜可实现为 `Pipe` 环节或 `Convolve` 卷积核。

## 版本

API 在 0.1.0 之后定型过一次（当时改了几个名字，见[变更记录](docs/zh-CN/CHANGELOG.md)的“从 0.1.0 升级”）。此后各版本只增加 API：

- 已导出的内容不删除、不改名、不改签名；每次推送都用 `apidiff` 核对，基础接口的签名、其选项与结果结构体的字段、各常量的值还由 `tests/api_lock_test.go` 在编译期写死。
- 由使用者实现的接口（`Operation`、`pipeline.Source`）不再增加方法，新能力以可选接口提供。
- 输出可能因更准确而变化（如 JPEG 文件改为 libjpeg-turbo 的字节），此类变化列在[变更记录](docs/zh-CN/CHANGELOG.md)的“升级”一节。
- 某个版本加的隐形水印，之后的每个版本都能读出（`tests/watermark_compat_test.go` 读取 0.2.0 加的水印）。

必须破坏 API 的版本将升主版本号。

## 参与贡献

欢迎提交 Issue 与 Pull Request，详见[贡献指南](.github/CONTRIBUTING.md)。

## 许可

MIT（[LICENSE](LICENSE)）。依赖只有 `golang.org/x/image`、`golang.org/x/text`（字体解析、Unicode 双向类别）、`golang.org/x/sys`（检测处理器指令集）和 `github.com/go-text/typesetting`（HarfBuzz 整形器的 Go 移植）。移植自其他项目的代码沿用其许可；各文件的来源见 [licenses/THIRD-PARTY.md](licenses/THIRD-PARTY.md)。

<details>
<summary>移植自其他项目的代码</summary>

| 来源 | 内容 | 许可 |
|---|---|---|
| Go 标准库、`golang.org/x/image`、`golang.org/x/text` | 改写的代码 | BSD（[licenses/LICENSE-GO](licenses/LICENSE-GO)） |
| libjpeg-turbo、mozjpeg | JPEG 解码的反 DCT 与上采样，编码的正 DCT、颜色转换与下采样；网格量化 | [licenses/LICENSE-LIBJPEG-TURBO](licenses/LICENSE-LIBJPEG-TURBO) |
| Pillow | 模糊与反锐化掩模 | MIT-CMU（[licenses/LICENSE-PILLOW](licenses/LICENSE-PILLOW)） |
| libwebp | 有损 WebP 编码的部分、WebP 解码的颜色换算 | BSD 及专利授权（[licenses/LICENSE-LIBWEBP](licenses/LICENSE-LIBWEBP)） |
| jpegli | JPEG 量化表 | BSD（[licenses/LICENSE-JPEGLI](licenses/LICENSE-JPEGLI)） |
| libdeflate | DEFLATE 压缩器 | MIT（[licenses/LICENSE-LIBDEFLATE](licenses/LICENSE-LIBDEFLATE)） |
| zopfli | 分块方法 | Apache 2.0（[licenses/LICENSE-ZOPFLI](licenses/LICENSE-ZOPFLI)） |
| oxipng | PNG 行滤波搜索 | MIT（[licenses/LICENSE-OXIPNG](licenses/LICENSE-OXIPNG)） |

</details>
