package router

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/hex"
	"math/big"
	"strings"
)

// Many routers have RSA keys of 512 bits, which crypto/rsa refuses. They hide
// the password from a listener only as well as the router can.
type rsaKey struct {
	n, e *big.Int
	size int // in bytes
}

func parseRSA(n, e string) (rsaKey, bool) {
	var k rsaKey
	var ok, ok2 bool
	k.n, ok = new(big.Int).SetString(n, 16)
	k.e, ok2 = new(big.Int).SetString(e, 16)
	if !ok || !ok2 || k.n.BitLen() < 512 || k.n.BitLen() > 8192 || k.e.BitLen() < 2 || k.e.BitLen() > 64 {
		return k, false
	}
	k.size = (k.n.BitLen() + 7) / 8
	return k, true
}

func (k rsaKey) raw(block []byte) string {
	c := new(big.Int).Exp(new(big.Int).SetBytes(block), k.e, k.n)
	return hex.EncodeToString(c.FillBytes(make([]byte, k.size)))
}

// v15 encrypts with the padding of PKCS #1 v1.5.
func (k rsaKey) v15(msg []byte) (string, error) {
	if len(msg) > k.size-11 {
		return "", odd("the password is too long")
	}
	b := make([]byte, k.size)
	b[1] = 2
	pad := b[2 : k.size-len(msg)-1]
	rand.Read(pad)
	for i := range pad {
		for pad[i] == 0 {
			rand.Read(pad[i : i+1])
		}
	}
	copy(b[k.size-len(msg):], msg)
	return k.raw(b), nil
}

const oaepExtra = 2*sha1.Size + 2

// oaep encrypts with OAEP and SHA-1.
func (k rsaKey) oaep(msg []byte) (string, error) {
	if len(msg) > k.size-oaepExtra {
		return "", odd("a key is too short")
	}
	b := make([]byte, k.size)
	seed, db := b[1:1+sha1.Size], b[1+sha1.Size:]
	rand.Read(seed)
	hash := sha1.Sum(nil)
	copy(db, hash[:])
	db[len(db)-len(msg)-1] = 1
	copy(db[len(db)-len(msg):], msg)
	mask(db, seed)
	mask(seed, db)
	return k.raw(b), nil
}

// mask is MGF1.
func mask(out, seed []byte) {
	for i, done := 0, 0; done < len(out); i++ {
		h := sha1.Sum(append(bytes.Clone(seed), byte(i>>24), byte(i>>16), byte(i>>8), byte(i)))
		for _, x := range h {
			if done == len(out) {
				return
			}
			out[done] ^= x
			done++
		}
	}
}

// aesKey is a key and IV of 16 characters each.
type aesKey struct{ key, iv string }

func newAES() aesKey {
	digits := func() string {
		b := make([]byte, 16)
		rand.Read(b)
		for i := range b {
			b[i] = '0' + b[i]%10
		}
		return string(b)
	}
	return aesKey{digits(), digits()}
}

func (k aesKey) String() string { return "k=" + k.key + "&i=" + k.iv }

func (k aesKey) seal(text string) string {
	c, _ := aes.NewCipher([]byte(k.key))
	n := aes.BlockSize - len(text)%aes.BlockSize
	b := append([]byte(text), bytes.Repeat([]byte{byte(n)}, n)...)
	cipher.NewCBCEncrypter(c, []byte(k.iv)).CryptBlocks(b, b)
	return base64.StdEncoding.EncodeToString(b)
}

func (k aesKey) open(text string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil || len(b) == 0 || len(b)%aes.BlockSize != 0 {
		return nil, odd("not encrypted as expected")
	}
	c, _ := aes.NewCipher([]byte(k.key))
	cipher.NewCBCDecrypter(c, []byte(k.iv)).CryptBlocks(b, b)
	n := int(b[len(b)-1])
	if n == 0 || n > aes.BlockSize {
		return nil, odd("not encrypted as expected")
	}
	return b[:len(b)-n], nil
}

// chunks splits s into parts of at most n bytes.
func chunks(s string, n int) (out []string) {
	for len(s) > n {
		out, s = append(out, s[:n]), s[n:]
	}
	return append(out, s)
}
