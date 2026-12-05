package visible

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"strings"

	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/font"
	"golang.org/x/image/math/f64"
	"golang.org/x/image/math/fixed"
)

// ShadowOptions 控制文字投影（drop shadow）。Enabled=false 时整段跳过。
type ShadowOptions struct {
	Enabled bool
	Dx      int         // 阴影相对文字的横向偏移（像素）
	Dy      int         // 阴影相对文字的纵向偏移（像素）
	Blur    int         // 高斯近似模糊半径（像素）；0 = 硬边阴影
	Color   color.NRGBA // 阴影颜色；零值视为不透明黑
	Opacity uint8       // 阴影自身不透明度（0-255），与文字不透明度相互独立
}

// DistortOptions 控制正弦波扭曲。Amplitude<=0 或 Wavelength<=0 时不扭曲。
type DistortOptions struct {
	Amplitude  float64 // 位移幅度（像素）
	Wavelength float64 // 波长（像素）；越小波纹越密
}

// Options 控制明水印的视觉表现。所有零值都有合理默认。
type Options struct {
	Text     string      // 必填；多行用 \n 分隔
	Color    color.NRGBA // 默认 #FFFFFF
	Opacity  uint8       // 0-255；0 视为默认 ~70 (≈28%)
	AngleDeg float64     // 倾角；默认 -30
	FontSize float64     // 像素；0 → 由 Render 按图片短边自适应
	SpacingX int         // tile 横向额外间隔；0 → 自适应
	SpacingY int         // tile 纵向额外间隔；0 → 自适应

	// StrokeWidth 描边宽度（像素，切比雪夫方形邻域）。0 = 不描边。
	// 兼容性约定：当 StrokeColor 为零值（{0,0,0,0}）时，Render 视为「旧默认」——
	// 自动回退到 1px 黑色 8 向描边，保持动态明水印原有观感不变。
	// 固定水印链路始终通过 toOptions 传入不透明 StrokeColor，因此能真正用 0 关闭描边。
	StrokeWidth int
	StrokeColor color.NRGBA

	Shadow  ShadowOptions  // 投影；零值（Enabled=false）时不渲染
	Distort DistortOptions // 扭曲；零值时不渲染
}

// Render 在 src 上叠加平铺斜向水印，返回新 image.Image（不改 src）。
// 调用前必须保证 face != nil；face 的字号应与 opts.FontSize 匹配（由调用方决定）。
func Render(src image.Image, opts Options, face font.Face) image.Image {
	bounds := src.Bounds()
	W, H := bounds.Dx(), bounds.Dy()
	if W <= 0 || H <= 0 || strings.TrimSpace(opts.Text) == "" || face == nil {
		return src
	}

	if opts.Opacity == 0 {
		opts.Opacity = 70
	}
	if opts.Color == (color.NRGBA{}) {
		opts.Color = color.NRGBA{255, 255, 255, 255}
	}
	if opts.AngleDeg == 0 {
		opts.AngleDeg = -30
	}

	// 描边解析：StrokeColor 为零值表示「旧默认」分支（1px 黑边），保持动态明水印观感。
	strokeW := opts.StrokeWidth
	strokeCol := opts.StrokeColor
	if strokeCol == (color.NRGBA{}) {
		strokeW = 1
		strokeCol = color.NRGBA{0, 0, 0, 255}
	}

	// tile 内部一律按"满不透明度"渲染，保证笔画+描边在重叠时形成锐利的实心字；
	// 最后由 applyOpacity 一次性乘上目标 alpha，避免多遍叠加导致"10% 看起来像 50%"。
	stamp := buildStamp(opts.Text, face, opts.Color, strokeW, strokeCol, opts.Shadow)
	tw := stamp.Bounds().Dx()
	th := stamp.Bounds().Dy()
	if tw <= 0 || th <= 0 {
		return src
	}

	stepX := tw + opts.SpacingX
	stepY := th + opts.SpacingY
	if opts.SpacingX <= 0 {
		stepX = tw + tw/2 + 24
	}
	if opts.SpacingY <= 0 {
		stepY = th*3 + 24
	}
	if stepX < tw+8 {
		stepX = tw + 8
	}
	if stepY < th+8 {
		stepY = th + 8
	}

	// 旋转后任何对角方向都覆盖 → 用对角线 + 一个 tile 边距
	diag := int(math.Hypot(float64(W), float64(H))) + tw + th + 16
	layer := image.NewRGBA(image.Rect(0, 0, diag, diag))
	for y := 0; y < diag; y += stepY {
		offset := 0
		if (y/stepY)%2 == 1 {
			offset = stepX / 2
		}
		for x := -stepX; x < diag; x += stepX {
			r := image.Rect(x+offset, y, x+offset+tw, y+th)
			draw.Draw(layer, r, stamp, image.Point{}, draw.Over)
		}
	}

	// 扭曲：在旋转前的平铺层上做正弦位移（轴对齐时位移可预期，再继承旋转）。
	if opts.Distort.Amplitude > 0 && opts.Distort.Wavelength > 0 {
		layer = applyDistortion(layer, opts.Distort.Amplitude, opts.Distort.Wavelength)
	}

	// 一次性把整张 layer 的 alpha 缩放到目标不透明度。
	// 必须在 Transform 之前做：CatmullRom 在透明背景边缘也会衰减，
	// 但乘 alpha 与重采样可交换，结果一致。
	applyOpacity(layer, opts.Opacity)

	out := image.NewRGBA(image.Rect(0, 0, W, H))
	draw.Draw(out, out.Bounds(), src, bounds.Min, draw.Src)

	angle := opts.AngleDeg * math.Pi / 180
	cos := math.Cos(angle)
	sin := math.Sin(angle)
	cx := float64(W) / 2
	cy := float64(H) / 2
	lx := float64(diag) / 2
	ly := float64(diag) / 2

	// s2d: src(layer) → dst(out)；将 layer 中心对齐到 out 中心，再绕 out 中心旋转 angle。
	m := f64.Aff3{
		cos, -sin, -cos*lx + sin*ly + cx,
		sin, cos, -sin*lx - cos*ly + cy,
	}
	// 文字是高对比度边缘，BiLinear（2×2 盒滤波）会明显糊；CatmullRom 双三次能保住笔画。
	xdraw.CatmullRom.Transform(out, m, layer, layer.Bounds(), xdraw.Over, nil)
	return out
}

// applyOpacity 把 RGBA 图所有像素的 alpha 通道按 (opacity/255) 缩放。
// RGBA 是预乘 alpha 存储，所以 R/G/B 也要一并缩放，否则透明区域会出现颜色残留。
func applyOpacity(img *image.RGBA, opacity uint8) {
	if opacity == 255 {
		return
	}
	mul := uint32(opacity)
	pix := img.Pix
	for i := 0; i < len(pix); i += 4 {
		pix[i] = uint8(uint32(pix[i]) * mul / 255)
		pix[i+1] = uint8(uint32(pix[i+1]) * mul / 255)
		pix[i+2] = uint8(uint32(pix[i+2]) * mul / 255)
		pix[i+3] = uint8(uint32(pix[i+3]) * mul / 255)
	}
}

// buildStamp 生成单个平铺单元：文字（含描边）+ 可选投影。
// 启用投影时单元会按 (blur + 偏移) 留边以容纳模糊扩散，避免平铺时被相邻单元裁切。
func buildStamp(text string, face font.Face, mainCol color.NRGBA, strokeW int, strokeCol color.NRGBA, sh ShadowOptions) *image.RGBA {
	tile := renderTextTile(text, face, mainCol, strokeW, strokeCol)
	if !sh.Enabled {
		return tile
	}
	col := sh.Color
	if col == (color.NRGBA{}) {
		col = color.NRGBA{0, 0, 0, 255}
	}
	op := sh.Opacity
	if op == 0 {
		op = 128
	}
	blur := sh.Blur
	if blur < 0 {
		blur = 0
	}
	if blur > 64 {
		blur = 64
	}

	tb := tile.Bounds()
	tw, th := tb.Dx(), tb.Dy()
	// 四周留边：模糊半径 + 偏移绝对值 + 1，保证模糊与偏移都不被裁掉。
	pad := blur + absInt(sh.Dx) + absInt(sh.Dy) + 1
	W, H := tw+2*pad, th+2*pad

	// 在留边画布上取文字 alpha → 模糊（模糊单 tile 极廉价，且平移不变，平铺等价）。
	pa := make([]uint8, W*H)
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			pa[(y+pad)*W+(x+pad)] = tile.Pix[y*tile.Stride+x*4+3]
		}
	}
	if blur > 0 {
		pa = boxBlurAlpha(pa, W, H, blur)
	}

	stamp := image.NewRGBA(image.Rect(0, 0, W, H))
	// 写阴影：把（已模糊的）alpha 整体平移 (Dx,Dy)，按阴影色×阴影不透明度预乘写入。
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			a := pa[y*W+x]
			if a == 0 {
				continue
			}
			dx := x + sh.Dx
			dy := y + sh.Dy
			if dx < 0 || dx >= W || dy < 0 || dy >= H {
				continue
			}
			sa := uint32(a) * uint32(op) / 255
			if sa == 0 {
				continue
			}
			idx := dy*stamp.Stride + dx*4
			stamp.Pix[idx+0] = uint8(uint32(col.R) * sa / 255)
			stamp.Pix[idx+1] = uint8(uint32(col.G) * sa / 255)
			stamp.Pix[idx+2] = uint8(uint32(col.B) * sa / 255)
			stamp.Pix[idx+3] = uint8(sa)
		}
	}
	// 文字盖在阴影之上（居中于留边画布）。
	draw.Draw(stamp, image.Rect(pad, pad, pad+tw, pad+th), tile, image.Point{}, draw.Over)
	return stamp
}

// boxBlurAlpha 对单通道 alpha 做 3 趟可分离盒式模糊（≈高斯）。返回新切片，不改入参。
func boxBlurAlpha(src []uint8, w, h, radius int) []uint8 {
	if radius <= 0 || w <= 0 || h <= 0 {
		out := make([]uint8, len(src))
		copy(out, src)
		return out
	}
	buf := make([]uint8, len(src))
	copy(buf, src)
	tmp := make([]uint8, len(src))
	for pass := 0; pass < 3; pass++ {
		boxBlurH(buf, tmp, w, h, radius)
		boxBlurV(tmp, buf, w, h, radius)
	}
	return buf
}

func boxBlurH(src, dst []uint8, w, h, radius int) {
	win := 2*radius + 1
	for y := 0; y < h; y++ {
		row := y * w
		var sum int
		// 初始化窗口（左边界外用首像素延拓）
		for k := -radius; k <= radius; k++ {
			sum += int(src[row+clampInt(k, 0, w-1)])
		}
		for x := 0; x < w; x++ {
			dst[row+x] = uint8(sum / win)
			addIdx := clampInt(x+radius+1, 0, w-1)
			subIdx := clampInt(x-radius, 0, w-1)
			sum += int(src[row+addIdx]) - int(src[row+subIdx])
		}
	}
}

func boxBlurV(src, dst []uint8, w, h, radius int) {
	win := 2*radius + 1
	for x := 0; x < w; x++ {
		var sum int
		for k := -radius; k <= radius; k++ {
			sum += int(src[clampInt(k, 0, h-1)*w+x])
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = uint8(sum / win)
			addIdx := clampInt(y+radius+1, 0, h-1)
			subIdx := clampInt(y-radius, 0, h-1)
			sum += int(src[addIdx*w+x]) - int(src[subIdx*w+x])
		}
	}
}

// applyDistortion 对预乘 RGBA 层做双轴正弦位移；bilinear 采样在预乘通道上进行
// （勿中途反预乘，否则透明边会出现彩色 fringe）。返回新层，不改入参。
func applyDistortion(src *image.RGBA, amp, wavelength float64) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dst := image.NewRGBA(b)
	twoPi := 2 * math.Pi
	for y := 0; y < h; y++ {
		shiftX := amp * math.Sin(twoPi*float64(y)/wavelength)
		for x := 0; x < w; x++ {
			shiftY := amp * math.Sin(twoPi*float64(x)/wavelength)
			sx := float64(x) + shiftX
			sy := float64(y) + shiftY
			r, g, bl, a := bilinearPremul(src, sx, sy)
			idx := y*dst.Stride + x*4
			dst.Pix[idx+0] = r
			dst.Pix[idx+1] = g
			dst.Pix[idx+2] = bl
			dst.Pix[idx+3] = a
		}
	}
	return dst
}

// bilinearPremul 对预乘 RGBA 做双线性采样；越界邻居按全透明计。
func bilinearPremul(src *image.RGBA, fx, fy float64) (uint8, uint8, uint8, uint8) {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	sample := func(xi, yi int) (float64, float64, float64, float64) {
		if xi < 0 || xi >= w || yi < 0 || yi >= h {
			return 0, 0, 0, 0
		}
		idx := yi*src.Stride + xi*4
		return float64(src.Pix[idx]), float64(src.Pix[idx+1]), float64(src.Pix[idx+2]), float64(src.Pix[idx+3])
	}

	wx0, wx1 := 1-tx, tx
	wy0, wy1 := 1-ty, ty
	r00, g00, b00, a00 := sample(x0, y0)
	r10, g10, b10, a10 := sample(x0+1, y0)
	r01, g01, b01, a01 := sample(x0, y0+1)
	r11, g11, b11, a11 := sample(x0+1, y0+1)

	mix := func(v00, v10, v01, v11 float64) uint8 {
		v := v00*wx0*wy0 + v10*wx1*wy0 + v01*wx0*wy1 + v11*wx1*wy1
		if v < 0 {
			v = 0
		}
		if v > 255 {
			v = 255
		}
		return uint8(v + 0.5)
	}
	return mix(r00, r10, r01, r11),
		mix(g00, g10, g01, g11),
		mix(b00, b10, b01, b11),
		mix(a00, a10, a01, a11)
}

// renderTextTile 把多行文字以满不透明度渲染到 RGBA tile 上，含 strokeW 像素描边。
// 不透明度由调用方在 tile/layer 层面统一乘，不在这里处理。
//
// strokeW=1 时使用切比雪夫（方形）邻域，等价于旧版「8 方向 1px 描边」；
// strokeW=0 不描边；更大值得到更粗的方形描边。
func renderTextTile(text string, face font.Face, c color.NRGBA, strokeW int, strokeCol color.NRGBA) *image.RGBA {
	lines := strings.Split(text, "\n")
	metrics := face.Metrics()
	lineH := (metrics.Ascent + metrics.Descent).Ceil()
	if lineH <= 0 {
		lineH = 16
	}

	// 测量最大行宽
	maxW := 0
	for _, ln := range lines {
		w := font.MeasureString(face, ln).Ceil()
		if w > maxW {
			maxW = w
		}
	}
	if maxW <= 0 {
		maxW = 1
	}

	// pad 留边防 CatmullRom 旋转重采样在 tile 边缘吃掉描边；描边越粗留边越多。
	pad := 3
	if strokeW+1 > pad {
		pad = strokeW + 1
	}
	tileW := maxW + pad*2
	tileH := lineH*len(lines) + pad*2
	tile := image.NewRGBA(image.Rect(0, 0, tileW, tileH))

	// tile 内部一律满不透明度，由调用方乘最终 opacity。
	mainCol := color.NRGBA{c.R, c.G, c.B, 255}
	outlineCol := color.NRGBA{strokeCol.R, strokeCol.G, strokeCol.B, 255}

	drawLines := func(col color.NRGBA, dx, dy int) {
		dr := &font.Drawer{
			Dst:  tile,
			Src:  image.NewUniform(col),
			Face: face,
		}
		for i, ln := range lines {
			baseline := pad + metrics.Ascent.Ceil() + i*lineH
			dr.Dot = fixed.P(pad+dx, baseline+dy)
			dr.DrawString(ln)
		}
	}

	// 描边：切比雪夫方形邻域，strokeW=1 即旧版 8 方向 1px 黑边。
	if strokeW > 0 {
		for dy := -strokeW; dy <= strokeW; dy++ {
			for dx := -strokeW; dx <= strokeW; dx++ {
				if dx == 0 && dy == 0 {
					continue
				}
				drawLines(outlineCol, dx, dy)
			}
		}
	}
	drawLines(mainCol, 0, 0)
	return tile
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func clampInt(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
