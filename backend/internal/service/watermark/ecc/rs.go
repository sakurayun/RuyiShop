// Package ecc 实现 Reed-Solomon over GF(256) 系统码，给水印 payload 增加纠错能力。
//
// 算法约定（与 Tomer Filiba RS coders 教程一致）：
//
//	接收码字 R = [r0, r1, ..., r_{n-1}]，把它视为多项式
//	R(x) = r0·x^{n-1} + r1·x^{n-2} + ... + r_{n-1}·x^0
//
//	syndrome S_i = R(α^i)，i=0..2t-1
//	若位置 p 处出错，错位多项式根为 α^{-(n-1-p)}
//	Chien search 反推，Forney 算错值
//
// 工程参数：fft-mag provider 用 RS(34, 16) → 16 字节 audit_id + 18 字节奇偶 = 272 bit，
// 可纠任意 9 字节翻转。
package ecc

import (
	"errors"
	"fmt"
)

const gfPrimitive = 0x11d

var (
	gfExp [512]byte
	gfLog [256]byte
)

func init() {
	x := byte(1)
	for i := 0; i < 255; i++ {
		gfExp[i] = x
		gfLog[x] = byte(i)
		x = gfMulNoTable(x, 2)
	}
	for i := 255; i < 512; i++ {
		gfExp[i] = gfExp[i-255]
	}
}

func gfMulNoTable(a, b byte) byte {
	var r byte
	for b != 0 {
		if b&1 != 0 {
			r ^= a
		}
		hi := a & 0x80
		a <<= 1
		if hi != 0 {
			a ^= byte(gfPrimitive & 0xff)
		}
		b >>= 1
	}
	return r
}

func gfMul(a, b byte) byte {
	if a == 0 || b == 0 {
		return 0
	}
	return gfExp[int(gfLog[a])+int(gfLog[b])]
}

func gfDiv(a, b byte) byte {
	if a == 0 {
		return 0
	}
	if b == 0 {
		panic("gf div by zero")
	}
	return gfExp[int(gfLog[a])+255-int(gfLog[b])]
}

// gfPow 接受任意整数指数（可为负），自动 mod 255。
func gfPow(a byte, p int) byte {
	if a == 0 {
		if p == 0 {
			return 1
		}
		return 0
	}
	x := int(gfLog[a]) * p
	x = ((x % 255) + 255) % 255
	return gfExp[x]
}

// generatorPoly 构造 RS 生成多项式 g(x) = (x-α^0)(x-α^1)...(x-α^{parity-1})
// 返回值 g 的长度 = parity + 1，按降幂排列：g[0]*x^parity + g[1]*x^{parity-1} + ...
func generatorPoly(parity int) []byte {
	g := []byte{1}
	for i := 0; i < parity; i++ {
		g = polyMul(g, []byte{1, gfExp[i]})
	}
	return g
}

// polyMul 两个多项式相乘（按降幂排列）。
func polyMul(a, b []byte) []byte {
	out := make([]byte, len(a)+len(b)-1)
	for i, av := range a {
		for j, bv := range b {
			out[i+j] ^= gfMul(av, bv)
		}
	}
	return out
}

// polyEval 在 x 处求值（按降幂排列：p[0]*x^{n-1} + p[1]*x^{n-2} + ... + p[n-1]）。Horner 法。
func polyEval(p []byte, x byte) byte {
	y := byte(0)
	for _, c := range p {
		y = gfMul(y, x) ^ c
	}
	return y
}

// Encode 系统码：output = data || parity，总长 = len(data) + parity。
//
// data 不会被修改；parity ≤ 64 即可（够覆盖任何实际场景）。
func Encode(data []byte, parity int) []byte {
	if parity <= 0 {
		out := make([]byte, len(data))
		copy(out, data)
		return out
	}
	g := generatorPoly(parity)
	out := make([]byte, len(data)+parity)
	copy(out, data)
	// 多项式长除：(data || zeros) / g
	for i := 0; i < len(data); i++ {
		coef := out[i]
		if coef == 0 {
			continue
		}
		for j := 1; j <= parity; j++ {
			out[i+j] ^= gfMul(g[j], coef)
		}
	}
	// out[0..k-1] 在除法过程中被改写为 0，恢复成 data；尾部已是余数
	copy(out, data)
	return out
}

// ErrTooManyErrors 错位数超过 RS 能力（⌊parity/2⌋）时返回。
var ErrTooManyErrors = errors.New("ecc: too many errors to correct")

// Decode 接收 n = k + parity 字节的码字，校正 ≤ ⌊parity/2⌋ 字节错误并返回 k 字节数据。
//
// 算法：syndromes → Berlekamp-Massey → Chien search → Forney。
func Decode(received []byte, parity int) ([]byte, error) {
	if parity <= 0 {
		out := make([]byte, len(received))
		copy(out, received)
		return out, nil
	}
	if len(received) <= parity {
		return nil, fmt.Errorf("ecc: received too short (%d ≤ parity %d)", len(received), parity)
	}
	n := len(received)
	k := n - parity

	// 1) Syndromes：S_i = R(α^i)
	synd := make([]byte, parity)
	hasError := false
	for i := 0; i < parity; i++ {
		s := polyEval(received, gfExp[i])
		synd[i] = s
		if s != 0 {
			hasError = true
		}
	}
	if !hasError {
		out := make([]byte, k)
		copy(out, received[:k])
		return out, nil
	}

	// 2) Berlekamp-Massey 找错位多项式 σ
	//
	// σ 按 **升幂** 存储：σ(x) = σ[0] + σ[1]·x + σ[2]·x² + ...
	sigma := []byte{1}
	bPoly := []byte{1}
	L := 0
	m := 1
	b := byte(1)
	for nIter := 0; nIter < parity; nIter++ {
		// 计算 discrepancy d = S[n] + Σ σ[i]·S[n-i]，i=1..L
		d := synd[nIter]
		for i := 1; i <= L; i++ {
			if i < len(sigma) && nIter-i >= 0 {
				d ^= gfMul(sigma[i], synd[nIter-i])
			}
		}
		if d == 0 {
			m++
			continue
		}
		// T = σ（备份）
		T := append([]byte{}, sigma...)
		// σ -= (d/b) · x^m · bPoly
		coef := gfDiv(d, b)
		need := len(bPoly) + m
		if need > len(sigma) {
			sigma = append(sigma, make([]byte, need-len(sigma))...)
		}
		for i, bv := range bPoly {
			sigma[i+m] ^= gfMul(coef, bv)
		}
		if 2*L <= nIter {
			L = nIter + 1 - L
			bPoly = T
			b = d
			m = 1
		} else {
			m++
		}
	}
	// 修剪 σ 尾部 0 系数
	for len(sigma) > 1 && sigma[len(sigma)-1] == 0 {
		sigma = sigma[:len(sigma)-1]
	}

	if L > parity/2 || L > len(sigma)-1 {
		return nil, ErrTooManyErrors
	}

	// 3) Chien search：找 σ 的根 α^{-i}，把 i 反映射到 received 数组的位置 p = n-1-i
	errPos := make([]int, 0, L)
	for i := 0; i < n; i++ {
		// 升幂多项式 σ 在 x = α^{-i} 处求值
		x := gfPow(2, -i)
		s := byte(0)
		xPow := byte(1)
		for _, sv := range sigma {
			s ^= gfMul(sv, xPow)
			xPow = gfMul(xPow, x)
		}
		if s == 0 {
			pos := n - 1 - i
			if pos >= 0 && pos < n {
				errPos = append(errPos, pos)
			}
		}
	}
	if len(errPos) == 0 || len(errPos) != L {
		return nil, ErrTooManyErrors
	}

	// 4) Forney：error magnitude = ω(X^{-1}) / σ'(X^{-1})
	//
	// ω(x) = (S(x) · σ(x)) mod x^parity，按升幂存储 S 与 σ
	syndPoly := append([]byte{}, synd...) // 升幂：S[0] + S[1]·x + ...
	omega := polyMulAsc(syndPoly, sigma)
	if len(omega) > parity {
		omega = omega[:parity]
	}

	corrected := append([]byte{}, received...)
	for _, pos := range errPos {
		// X = α^{n-1-pos}, X_inv = α^{-(n-1-pos)}
		xVal := gfPow(2, n-1-pos)
		xinv := gfPow(2, -(n - 1 - pos))
		// ω(X_inv)
		var ov byte
		xPow := byte(1)
		for _, c := range omega {
			ov ^= gfMul(c, xPow)
			xPow = gfMul(xPow, xinv)
		}
		// σ'(X_inv)：按 GF(2) 形式导数仅保留奇次项 σ'(x) = Σ_{j odd} σ[j]·x^{j-1}
		var sp byte
		for j := 1; j < len(sigma); j += 2 {
			sp ^= gfMul(sigma[j], gfPow(xinv, j-1))
		}
		if sp == 0 {
			return nil, ErrTooManyErrors
		}
		// Forney（σ(x)=∏(1-Xk·x) 约定）：e = X · ω(X⁻¹) / σ'(X⁻¹)
		errMag := gfMul(xVal, gfDiv(ov, sp))
		corrected[pos] ^= errMag
	}

	out := make([]byte, k)
	copy(out, corrected[:k])
	return out, nil
}

// polyMulAsc 升幂多项式相乘（与 polyMul 一致，仅命名强调升幂语义）。
func polyMulAsc(a, b []byte) []byte {
	if len(a) == 0 || len(b) == 0 {
		return nil
	}
	out := make([]byte, len(a)+len(b)-1)
	for i, av := range a {
		for j, bv := range b {
			out[i+j] ^= gfMul(av, bv)
		}
	}
	return out
}
