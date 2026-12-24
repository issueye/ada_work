package tts

// Edge TTS Sec-MS-GEC v2 令牌计算。与 edge-tts 7.4.2 的自定义 SHA-256 与 CS64
// 摘要算法逐语句对应（中间用 uint64 运算，仅在原算法 & 0xffffffff 的位置截断），
// 由 edge_drm_test.go 对照参考令牌做精确校验。

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	gecTrustedClientToken = "6A5AA1D4EAFF4E9FB37E23D68491D6F4"
	gecWSEndpoint         = "wss://speech.platform.bing.com/consumer/speech/synthesize/readaloud/edge/v1"
	gecWinEpoch           = 11644473600.0
	gecChromiumFullVer    = "143.0.3650.75"
	gecSecMSVersion       = "2-" + gecChromiumFullVer
	gecChromiumMajor      = "143"
)

const gecMask = uint64(0xffffffff)

func gecRol16(v uint64) uint64 { return ((v << 16) | (v >> 16)) & gecMask }

func gecSigma0(v uint64) uint64 {
	return ((v >> 7) ^ (v << 25) ^ (v >> 18) ^ (v << 14) ^ (v >> 3)) & gecMask
}
func gecSigma1(v uint64) uint64 {
	return ((v >> 17) ^ (v << 15) ^ (v >> 19) ^ (v << 13) ^ (v >> 10)) & gecMask
}

func gecExpandSchedule(words []uint64, firstWord int) []uint64 {
	words = append(words, make([]uint64, 64-len(words))...)
	for index := firstWord; index < 64; index++ {
		x, y := words[index-2], words[index-15]
		sigma1 := (x >> 17) ^ (x << 15) ^ (x >> 19) ^ (x << 13) ^ (x >> 10)
		sigma0 := (y >> 7) ^ (y << 25) ^ (y >> 18) ^ (y << 14) ^ (y >> 3)
		words[index] = (sigma1 + words[index-7] + sigma0 + words[index-16]) & gecMask
	}
	return words
}

func gecRounds(state [8]uint64, words []uint64, firstRound int) [8]uint64 {
	a, b, c, d, e, f, g, h := state[0], state[1], state[2], state[3], state[4], state[5], state[6], state[7]
	constants := gecSHA256Rounds[:]
	if firstRound == 14 {
		constants = gecSHA256BlockConstants[:]
	}
	// 标准逐轮迭代；Python 侧 8 路展开的寄存器轮换与该循环逐位等价（测试向量已验证）。
	for index := firstRound; index < 64; index++ {
		rotE := e * 0x100000001
		rotA := a * 0x100000001
		t1 := h + ((rotE >> 6) ^ (rotE >> 11) ^ (rotE >> 25)) + (g ^ (e & (f ^ g))) + constants[index] + words[index]
		t2 := ((rotA >> 2) ^ (rotA >> 13) ^ (rotA >> 22)) + ((a & b) | (c & (a | b)))
		a, b, c, d, e, f, g, h = (t1+t2)&gecMask, a, b, c, (d+t1)&gecMask, e, f, g
	}
	return [8]uint64{a, b, c, d, e, f, g, h}
}

func gecSHA256Init(data []byte) [8]uint64 {
	words := make([]uint64, 15, 64)
	words[14] = uint64(data[0])<<16 | uint64(data[1])<<8 | uint64(data[2])
	words = append(words, uint64(binary.BigEndian.Uint32(data[3:7])))
	for index := 16; index < 30; index++ {
		value := gecSHA256Schedule[index-16]
		if index-2 >= 14 {
			if index == 16 {
				value += gecSigma1(words[index-2]) ^ gecSigma1Adjustment
			} else {
				value += gecSigma1(words[index-2])
			}
		}
		if index-7 >= 14 {
			value += words[index-7]
		}
		if index-15 >= 14 {
			if index == 29 {
				value += gecSigma0(words[index-15]) ^ gecSigma0Adjustment
			} else {
				value += gecSigma0(words[index-15])
			}
		}
		words = append(words, value&gecMask)
	}
	last := (gecSigma1(words[28]) + words[23] + gecSigma0(words[15]) + words[14] + gecSHA256Adjustment - uint64(gecSHA256Rounds[14])) & gecMask
	words = append(words, last)
	words = gecExpandSchedule(words, 31)
	working := gecRounds(gecSHA256State, words, 14)
	for i := range working {
		working[i] = (working[i] + gecSHA256Initial[i]) & gecMask
	}
	return working
}

func gecSHA256Digest(data []byte) []byte {
	length := 57 + len(data)
	padded := append([]byte(nil), data[7:]...)
	padded = append(padded, 0x80)
	padLen := (55 - length) % 64
	if padLen < 0 {
		padLen += 64
	}
	padded = append(padded, make([]byte, padLen)...)
	var lenBuf [8]byte
	binary.BigEndian.PutUint64(lenBuf[:], uint64(length)*8)
	padded = append(padded, lenBuf[:]...)

	state := gecSHA256Init(data[:7])
	for offset := 0; offset < len(padded); offset += 64 {
		words := make([]uint64, 16, 64)
		for i := 0; i < 16; i++ {
			words[i] = uint64(binary.BigEndian.Uint32(padded[offset+i*4 : offset+i*4+4]))
		}
		words = gecExpandSchedule(words, 16)
		working := gecRounds(state, words, 0)
		for i := range state {
			state[i] = (state[i] + working[i]) & gecMask
		}
	}
	out := make([]byte, 32)
	for i, v := range state {
		binary.BigEndian.PutUint32(out[i*4:i*4+4], uint32(v))
	}
	return out
}

func gecCS64Digest(data, digest []byte) (uint32, uint32) {
	keyA := uint64(binary.LittleEndian.Uint32(digest[0:4])) | 1
	keyB := uint64(binary.LittleEndian.Uint32(digest[4:8])) | 1
	factors := [2]uint64{(keyA * gecCS64Factor) & gecMask, (keyB * gecCS64Factor) & gecMask}
	terms := make([]uint64, 0, len(gecCS64Coeffs)+16)
	offsets := make([]uint64, 0, len(gecCS64Offsets)+16)
	for index, coeff := range gecCS64Coeffs {
		terms = append(terms, (uint64(coeff)*factors[index%2])&gecMask)
		offsets = append(offsets, uint64(gecCS64Offsets[index]))
	}
	buf := append([]byte{0}, data...)
	for i := len(buf); i%4 != 0; i++ {
		buf = append(buf, 0)
	}
	if len(buf)%8 != 0 {
		buf = append(buf, make([]byte, 4)...)
	}
	index := 0
	for off := 0; off+4 <= len(buf); off += 4 {
		word := uint64(binary.LittleEndian.Uint32(buf[off : off+4]))
		var term, offset uint64
		if index%2 == 0 {
			term = word * keyA
			offset = gecRol16(word) * 0xEF0569FB
		} else {
			term = word * keyB
			offset = gecRol16(word) * 0xC31713DB
		}
		if index == 0 {
			term += gecCS64Adjustment0 * factors[0]
			offset += gecCS64Adjustment1
		}
		terms = append(terms, term&gecMask)
		offsets = append(offsets, offset&gecMask)
		index++
	}
	var swapAcc, swapLast, state, acc uint64
	for i := 0; i+1 < len(terms); i += 2 {
		x, y := terms[i], terms[i+1]
		t := gecRol16((offsets[i] + x) & gecMask)
		q := (t * 0x76F50F34) & gecMask
		swapAcc += (gecRol16(q)*0xC3EFEA97 + q) & gecMask
		t = gecRol16((offsets[i+1] + y) & gecMask)
		q = (t * 0x1881CE3C) & gecMask
		swapLast = (gecRol16(q)*0x35BD1EC9 + q) & gecMask
		swapAcc = (swapAcc + swapLast) & gecMask

		state = (state*keyA + x) & gecMask
		state = (gecRol16(state) * 0xCF98B111) & gecMask
		state = (gecRol16(state) * 0x87085B9F) & gecMask
		state = (gecRol16(state) * 0x12CEB96D) & gecMask
		state = (gecRol16(state) * 0x257E1D83) & gecMask
		acc += state
		t = (state*keyB + y) & gecMask
		t = (gecRol16(t) * 0xA27416F5) & gecMask
		t = (gecRol16(t) * 0xD38396FF) & gecMask
		state = (gecRol16((gecRol16(t)*0x7C932B89)&gecMask) * 0xBFA49F69) & gecMask
		acc = (acc + state) & gecMask
	}
	return uint32(swapLast ^ state), uint32(swapAcc ^ acc)
}

// secMSGECTokenAt 计算给定 Unix 时间戳（秒）下的 Sec-MS-GEC v2 值。
func secMSGECTokenAt(unixTimestamp float64) string {
	ticks := float64(unixTimestamp) + gecWinEpoch
	ticks -= math.Mod(ticks, 300)
	ticks *= 1e9 / 100
	str := strconv.FormatFloat(ticks, 'f', 0, 64) + gecTrustedClientToken
	digest := gecSHA256Digest([]byte(str))
	w0, w1 := gecCS64Digest([]byte(str), digest)
	cs64Hex := strings.ToUpper(hex.EncodeToString([]byte{
		byte(w0), byte(w0 >> 8), byte(w0 >> 16), byte(w0 >> 24),
		byte(w1), byte(w1 >> 8), byte(w1 >> 16), byte(w1 >> 24),
	}))
	return cs64Hex + "-" + strings.ToUpper(hex.EncodeToString(digest))
}

// secMSGECToken 计算当前时刻（含时钟偏差修正）的 Sec-MS-GEC。
func secMSGECToken(skewSeconds float64) string {
	return secMSGECTokenAt(float64(time.Now().UTC().UnixNano())/1e9 + skewSeconds)
}

// clockSkewFromDateHeader 解析服务器 Date 头并算出应补偿的秒差（server - local）。
func clockSkewFromDateHeader(dateHeader string) (float64, bool) {
	t, err := time.Parse(http.TimeFormat, dateHeader)
	if err != nil {
		return 0, false
	}
	return float64(t.UnixNano())/1e9 - float64(time.Now().UTC().UnixNano())/1e9, true
}

// muidHeaderValue 生成 32 位大写十六进制 MUID Cookie。
func muidHeaderValue() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return strings.ToUpper(hex.EncodeToString(b[:]))
}
