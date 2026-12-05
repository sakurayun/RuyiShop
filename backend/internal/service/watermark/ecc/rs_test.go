package ecc

import (
	"bytes"
	"math/rand"
	"testing"
)

func TestEncodeDecodeNoError(t *testing.T) {
	data := []byte("HELLO_WORLD_1234")
	enc := Encode(data, 16)
	if len(enc) != len(data)+16 {
		t.Fatalf("encoded length = %d, want %d", len(enc), len(data)+16)
	}
	dec, err := Decode(enc, 16)
	if err != nil {
		t.Fatalf("decode no-error: %v", err)
	}
	if !bytes.Equal(dec, data) {
		t.Fatalf("got %q, want %q", dec, data)
	}
}

func TestDecodeCorrectsSingleError(t *testing.T) {
	data := []byte("0123456789ABCDEF")
	enc := Encode(data, 16)
	enc[5] ^= 0xAA // 翻转一个字节
	dec, err := Decode(enc, 16)
	if err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !bytes.Equal(dec, data) {
		t.Fatalf("got %q, want %q", dec, data)
	}
}

func TestDecodeCorrectsMaxErrors(t *testing.T) {
	data := bytes.Repeat([]byte{0xFE}, 16)
	parity := 18
	enc := Encode(data, parity)
	// 翻转 parity/2 = 9 字节（最大可纠错数）
	rng := rand.New(rand.NewSource(42))
	positions := rng.Perm(len(enc))[:9]
	for _, p := range positions {
		enc[p] ^= 0x77
	}
	dec, err := Decode(enc, parity)
	if err != nil {
		t.Fatalf("decode max errors: %v", err)
	}
	if !bytes.Equal(dec, data) {
		t.Fatalf("got %x, want %x", dec, data)
	}
}

func TestDecodeFailsOnTooManyErrors(t *testing.T) {
	data := []byte("X")
	enc := Encode(bytes.Repeat(data, 16), 8)
	// 翻 5 字节 > parity/2=4
	for i := 0; i < 5; i++ {
		enc[i] ^= 0xFF
	}
	if _, err := Decode(enc, 8); err == nil {
		t.Fatal("expected ErrTooManyErrors")
	}
}
