package chat

import (
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
)

const attachmentBlockSize = 256 << 10
const attachmentFrameOverhead = 4 + 12 + 16

var attachmentMagic = []byte("FRUNICATE-FILE\x01")

// Attachments use authenticated frames in the same format throughout upload
// and download. Binding each frame to the attachment and plaintext offset
// protects against substitution and reordering.
func attachmentAAD(id, offset int64, length uint32) [20]byte {
	var aad [20]byte
	binary.BigEndian.PutUint64(aad[:8], uint64(id))
	binary.BigEndian.PutUint64(aad[8:16], uint64(offset))
	binary.BigEndian.PutUint32(aad[16:], length)
	return aad
}

func encryptedAttachmentSize(plain int64, header bool) int64 {
	if plain <= 0 {
		return 0
	}
	overhead := (1 + (plain-1)/attachmentBlockSize) * attachmentFrameOverhead
	if header {
		overhead += int64(len(attachmentMagic))
	}
	if math.MaxInt64-plain < overhead {
		return math.MaxInt64
	}
	return plain + overhead
}

func (c *CloudCipher) writeAttachment(dst io.Writer, src io.Reader, id, offset int64, header bool) (int64, error) {
	var written int64
	plain := make([]byte, attachmentBlockSize)
	frame := make([]byte, 4+c.gcm.NonceSize(), attachmentBlockSize+attachmentFrameOverhead)
	for {
		n, err := io.ReadFull(src, plain)
		if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
			return written, err
		}
		if n == 0 {
			return written, nil
		}
		if header && written == 0 {
			if _, writeErr := dst.Write(attachmentMagic); writeErr != nil {
				return written, writeErr
			}
		}
		binary.BigEndian.PutUint32(frame[:4], uint32(n))
		nonce := frame[4:]
		if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
			return written, err
		}
		aad := attachmentAAD(id, offset+written, uint32(n))
		sealed := c.gcm.Seal(frame, nonce, plain[:n], aad[:])
		if _, err := dst.Write(sealed); err != nil {
			return written, err
		}
		written += int64(n)
		if n < len(plain) {
			return written, nil
		}
	}
}

// When expected is negative, read to a frame boundary at EOF. This is
// used only to recover a legacy staged conversion interrupted by restart.
func (c *CloudCipher) readAttachment(dst io.Writer, src io.Reader, id, expected int64) (int64, error) {
	header := make([]byte, len(attachmentMagic))
	if _, err := io.ReadFull(src, header); err != nil || !bytes.Equal(header, attachmentMagic) {
		return 0, errors.New("invalid attachment header")
	}
	frame := make([]byte, attachmentBlockSize+attachmentFrameOverhead)
	var offset int64
	for {
		_, err := io.ReadFull(src, frame[:4])
		if errors.Is(err, io.EOF) && (expected < 0 || offset == expected) {
			return offset, nil
		}
		if err != nil {
			return offset, io.ErrUnexpectedEOF
		}
		length := binary.BigEndian.Uint32(frame[:4])
		if length == 0 || length > attachmentBlockSize || expected >= 0 && int64(length) > expected-offset {
			return offset, errors.New("invalid attachment frame length")
		}
		head := 4 + c.gcm.NonceSize()
		payload := frame[head : head+int(length)+c.gcm.Overhead()]
		if _, err := io.ReadFull(src, frame[4:head+len(payload)]); err != nil {
			return offset, err
		}
		aad := attachmentAAD(id, offset, length)
		plain, err := c.gcm.Open(payload[:0], frame[4:head], payload, aad[:])
		if err != nil {
			return offset, fmt.Errorf("authenticate attachment frame: %w", err)
		}
		if _, err := dst.Write(plain); err != nil {
			return offset, err
		}
		offset += int64(length)
	}
}
