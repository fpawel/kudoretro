package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessAvatarConvertsSupportedFormatsToMetadataFreeJPEG(t *testing.T) {
	fixtures := map[string][]byte{
		"jpeg": encodeTestJPEG(t, 24, 16),
		"png":  encodeTestPNG(t, 24, 16),
		"webp": mustDecodeBase64(t, "UklGRrIBAABXRUJQVlA4TKUBAAAvSsAYAA8w//M///MfeJAkbXvaSG7m8Q3GfYSBJekwQztm/IcZlgwnmWImn2BK7aFmBtnVir6q//8VOkFE/xm4baTIu8c48ArEo6+B3zFKYln3pqClSCKX0begFTAXFOLXHSyF8cCNcZEG4OywuA4KVVfJCiArU7GAgJI8+lJP/OKMT/fBAjevg1cYB7YVkFuWga2lyPi5I0HFy5YTpWIHg0RZpkniRVW9odHAKOwosWuOGdxIyn2OvaCDvhg/we6TwadPBPbqBV58MsLmMJ8yZnOWk8SRz4N+QoyPL+MnamzMvcE1rHNEr91F9GKZPVUcS9w7PhhH36suB9qPeYb/oLk6cuTiJ0wOK3m5h1cKjW6EVZCYMK7dxcKCBdgP9HkKr9gkAO2P8GKZGWVdIAatQa+1IDpt6qyorVwdy01xdW8Jkfk6xjEXmVQQ+HQdFr6OKhIN34dXWq0+0qr6EJSCeeVLH9+gvGTLyqM65PQ44ihzlTXxQKjKbAvshXgir7Lil9w4L2bvMycmjQcqXaMCO6BlY28i+FOLzbfI1vEqxAhotocAAA=="),
	}
	for format, source := range fixtures {
		t.Run(format, func(t *testing.T) {
			result, err := ProcessAvatar(bytes.NewReader(source))
			require.NoError(t, err)
			config, outputFormat, err := image.DecodeConfig(bytes.NewReader(result))
			require.NoError(t, err)
			assert.Equal(t, "jpeg", outputFormat)
			assert.Equal(t, image.Point{X: 256, Y: 256}, image.Point{X: config.Width, Y: config.Height})
			assert.NotContains(t, string(result), "Exif\x00\x00")
		})
	}
}

func TestProcessAvatarAcceptsLargeImageAndRejectsExcessiveResolutionFromHeader(t *testing.T) {
	large := encodeTestJPEG(t, 6000, 4000)
	result, err := ProcessAvatar(bytes.NewReader(large))
	require.NoError(t, err)
	config, _, err := image.DecodeConfig(bytes.NewReader(result))
	require.NoError(t, err)
	assert.Equal(t, image.Point{X: 256, Y: 256}, image.Point{X: config.Width, Y: config.Height})

	_, err = ProcessAvatar(bytes.NewReader(pngHeader(10000, 10000)))
	assert.ErrorIs(t, err, ErrAvatarTooLarge)
}

func TestProcessAvatarRejectsUnsupportedAndUnreadableFiles(t *testing.T) {
	gif := mustDecodeBase64(t, "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	_, err := ProcessAvatar(bytes.NewReader(gif))
	require.ErrorIs(t, err, ErrAvatarUnsupportedFormat)
	_, err = ProcessAvatar(bytes.NewReader([]byte("not an image")))
	require.ErrorIs(t, err, ErrAvatarUnreadable)
}

func TestProcessAvatarAppliesJPEGOrientationSix(t *testing.T) {
	imageData := image.NewRGBA(image.Rect(0, 0, 600, 400))
	for y := 0; y < 400; y++ {
		for x := 0; x < 600; x++ {
			if x < 300 {
				imageData.Set(x, y, color.RGBA{R: 240, A: 255})
			} else {
				imageData.Set(x, y, color.RGBA{B: 240, A: 255})
			}
		}
	}
	var jpegBytes bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegBytes, imageData, &jpeg.Options{Quality: 95}))
	input := addExifOrientation(jpegBytes.Bytes(), 6)
	result, err := ProcessAvatar(bytes.NewReader(input))
	require.NoError(t, err)
	decoded, err := jpeg.Decode(bytes.NewReader(result))
	require.NoError(t, err)
	top, ok := color.RGBAModel.Convert(decoded.At(128, 12)).(color.RGBA)
	require.True(t, ok)
	bottom, ok := color.RGBAModel.Convert(decoded.At(128, 244)).(color.RGBA)
	require.True(t, ok)
	assert.Greater(t, top.R, top.B)
	assert.Greater(t, bottom.B, bottom.R)
}

func encodeTestJPEG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: 255})
		}
	}
	var output bytes.Buffer
	require.NoError(t, jpeg.Encode(&output, img, &jpeg.Options{Quality: 90}))
	return output.Bytes()
}

func encodeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	var output bytes.Buffer
	require.NoError(t, png.Encode(&output, img))
	return output.Bytes()
}

func pngHeader(width, height int) []byte {
	data := append([]byte(nil), []byte("\x89PNG\r\n\x1a\n")...)
	chunk := make([]byte, 25)
	binary.BigEndian.PutUint32(chunk[:4], 13)
	copy(chunk[4:8], "IHDR")
	binary.BigEndian.PutUint32(chunk[8:12], uint32(width))   //nolint:gosec // Тест использует только заранее ограниченные размеры изображения.
	binary.BigEndian.PutUint32(chunk[12:16], uint32(height)) //nolint:gosec // Тест использует только заранее ограниченные размеры изображения.
	chunk[16] = 8
	chunk[17] = 6
	chunk[18] = 0
	chunk[19] = 0
	chunk[20] = 0
	crc := crc32.ChecksumIEEE(chunk[4:21])
	binary.BigEndian.PutUint32(chunk[21:25], crc)
	return append(data, chunk[:25]...)
}

func addExifOrientation(jpegData []byte, orientation uint16) []byte {
	tiff := []byte{0x49, 0x49, 0x2a, 0x00, 0x08, 0x00, 0x00, 0x00, 0x01, 0x00, 0x12, 0x01, 0x03, 0x00, 0x01, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00}
	binary.LittleEndian.PutUint16(tiff[18:20], orientation)
	payload := append([]byte("Exif\x00\x00"), tiff...)
	segment := []byte{0xff, 0xe1, 0, 0}
	binary.BigEndian.PutUint16(segment[2:4], uint16(len(payload)+2)) //nolint:gosec // Тест использует только заранее ограниченные размеры изображения.
	segment = append(segment, payload...)
	return append(append(append([]byte{}, jpegData[:2]...), segment...), jpegData[2:]...)
}

func mustDecodeBase64(t *testing.T, value string) []byte {
	t.Helper()
	data, err := base64.StdEncoding.DecodeString(value)
	require.NoError(t, err)
	return data
}
