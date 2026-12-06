package ffmpeg

import (
	"math/big"
	"unsafe"
)

// AVNOPTS 对应 FFmpeg 的 AV_NOPTS_VALUE（int64 最小值）。
// AVNOPTS mirrors AV_NOPTS_VALUE.
const AVNOPTS int64 = -9223372036854775808

// avRescaleQ 实现 av_rescale_q 的舍入语义（四舍五入、远离零）。
//
// 在 Go 侧实现而不是调用 av_packet_rescale_ts，是为了避免 purego 传
// 结构体参数时的 ABI 细节，同时保证跨平台行为一致。
//
// avRescaleQ implements av_rescale_q's round-half-away-from-zero semantics.
// Doing the math in Go avoids passing structs by value through purego.
func avRescaleQ(a int64, src, dst AVRational) int64 {
	if a == AVNOPTS {
		return a
	}
	if src.Num == 0 || src.Den == 0 || dst.Num == 0 || dst.Den == 0 {
		return a
	}

	num := new(big.Int).SetInt64(int64(src.Num))
	num.Mul(num, big.NewInt(int64(dst.Den)))

	den := new(big.Int).SetInt64(int64(src.Den))
	den.Mul(den, big.NewInt(int64(dst.Num)))
	if den.Sign() == 0 {
		return a
	}

	x := new(big.Int).SetInt64(a)
	x.Mul(x, num)

	half := new(big.Int).Quo(den, big.NewInt(2))
	if x.Sign() >= 0 {
		x.Add(x, half)
	} else {
		x.Sub(x, half)
	}
	x.Quo(x, den)
	if !x.IsInt64() {
		return a
	}
	return x.Int64()
}

// rescalePacketTS 把 AVPacket 的时间戳从 src 时基转换到 dst 时基。
// rescalePacketTS converts packet timestamps from src to dst time base.
func rescalePacketTS(pkt unsafe.Pointer, src, dst AVRational) {
	if pkt == nil {
		return
	}
	if v := packetPts(pkt); v != AVNOPTS {
		setPacketPts(pkt, avRescaleQ(v, src, dst))
	}
	if v := packetDts(pkt); v != AVNOPTS {
		setPacketDts(pkt, avRescaleQ(v, src, dst))
	}
	if v := packetDuration(pkt); v != AVNOPTS && v != 0 {
		setPacketDuration(pkt, avRescaleQ(v, src, dst))
	}
}
