package app

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestProcessAvatarConvertsSupportedFormatsToMetadataFreeJPEG(t *testing.T) {
	t.Parallel()
	fixtures := map[string][]byte{
		"jpeg": encodeTestJPEG(t, 24, 16),
		"png":  encodeTestPNG(t, 24, 16),
		"webp": mustDecodeBase64(t, "UklGRrIBAABXRUJQVlA4TKUBAAAvSsAYAA8w//M///MfeJAkbXvaSG7m8Q3GfYSBJekwQztm/IcZlgwnmWImn2BK7aFmBtnVir6q//8VOkFE/xm4baTIu8c48ArEo6+B3zFKYln3pqClSCKX0begFTAXFOLXHSyF8cCNcZEG4OywuA4KVVfJCiArU7GAgJI8+lJP/OKMT/fBAjevg1cYB7YVkFuWga2lyPi5I0HFy5YTpWIHg0RZpkniRVW9odHAKOwosWuOGdxIyn2OvaCDvhg/we6TwadPBPbqBV58MsLmMJ8yZnOWk8SRz4N+QoyPL+MnamzMvcE1rHNEr91F9GKZPVUcS9w7PhhH36suB9qPeYb/oLk6cuTiJ0wOK3m5h1cKjW6EVZCYMK7dxcKCBdgP9HkKr9gkAO2P8GKZGWVdIAatQa+1IDpt6qyorVwdy01xdW8Jkfk6xjEXmVQQ+HQdFr6OKhIN34dXWq0+0qr6EJSCeeVLH9+gvGTLyqM65PQ44ihzlTXxQKjKbAvshXgir7Lil9w4L2bvMycmjQcqXaMCO6BlY28i+FOLzbfI1vEqxAhotocAAA=="),
	}
	for format, source := range fixtures {
		t.Run(format, func(t *testing.T) {
			t.Parallel()
			result, err := ProcessAvatar(bytes.NewReader(source), AvatarCrop{})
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
	t.Parallel()
	large := encodeTestJPEG(t, 4000, 3000)
	result, err := ProcessAvatar(bytes.NewReader(large), AvatarCrop{})
	require.NoError(t, err)
	config, _, err := image.DecodeConfig(bytes.NewReader(result))
	require.NoError(t, err)
	assert.Equal(t, image.Point{X: 256, Y: 256}, image.Point{X: config.Width, Y: config.Height})

	_, err = ProcessAvatar(bytes.NewReader(pngHeader(10000, 10000)), AvatarCrop{})
	assert.ErrorIs(t, err, ErrAvatarTooLarge)
}

func TestProcessAvatarRejectsUnsupportedAndUnreadableFiles(t *testing.T) {
	t.Parallel()
	gif := mustDecodeBase64(t, "R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")
	_, err := ProcessAvatar(bytes.NewReader(gif), AvatarCrop{})
	require.ErrorIs(t, err, ErrAvatarUnsupportedFormat)
	_, err = ProcessAvatar(bytes.NewReader([]byte("not an image")), AvatarCrop{})
	require.ErrorIs(t, err, ErrAvatarUnreadable)
}

func TestProcessAvatarAppliesJPEGOrientationSix(t *testing.T) {
	t.Parallel()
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
	result, err := ProcessAvatar(bytes.NewReader(input), AvatarCrop{})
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

func TestProcessAvatarUsesSelectedCropCorners(t *testing.T) {
	t.Parallel()
	imageData := quadrantImage(200, 200)
	tests := []struct {
		name  string
		crop  AvatarCrop
		red   bool
		green bool
		blue  bool
	}{
		{name: "top left", crop: AvatarCrop{X: 0, Y: 0, Size: 0.5, Set: true}, red: true},
		{name: "bottom right", crop: AvatarCrop{X: 0.5, Y: 0.5, Size: 0.5, Set: true}, red: true, green: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			result, err := ProcessAvatar(bytes.NewReader(encodeImagePNG(t, imageData)), test.crop)
			require.NoError(t, err)
			decoded, err := jpeg.Decode(bytes.NewReader(result))
			require.NoError(t, err)
			pixel, ok := color.RGBAModel.Convert(decoded.At(128, 128)).(color.RGBA)
			require.True(t, ok)
			assert.Equal(t, test.red, pixel.R > 180)
			assert.Equal(t, test.green, pixel.G > 180)
			assert.Equal(t, test.blue, pixel.B > 180)
		})
	}
}

func TestProcessAvatarCropUsesExifOrientedCoordinates(t *testing.T) {
	t.Parallel()
	imageData := quadrantImage(600, 400)
	var jpegBytes bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegBytes, imageData, &jpeg.Options{Quality: 95}))
	input := addExifOrientation(jpegBytes.Bytes(), 6)
	result, err := ProcessAvatar(bytes.NewReader(input), AvatarCrop{X: 0, Y: 0, Size: 0.5, Set: true})
	require.NoError(t, err)
	decoded, err := jpeg.Decode(bytes.NewReader(result))
	require.NoError(t, err)
	pixel, ok := color.RGBAModel.Convert(decoded.At(128, 128)).(color.RGBA)
	require.True(t, ok)
	assert.Greater(t, pixel.B, pixel.R, "top-left of the oriented image should map to original bottom-left quadrant")
}

func TestProcessAvatarCropMatchesFullImageOrientationForEveryExifValue(t *testing.T) {
	t.Parallel()
	source := image.NewRGBA(image.Rect(0, 0, 320, 240))
	for y := 0; y < source.Bounds().Dy(); y++ {
		for x := 0; x < source.Bounds().Dx(); x++ {
			shade := uint8(x*180/320 + y*70/240)
			source.Set(x, y, color.RGBA{R: shade, G: shade, B: shade, A: 255})
		}
	}
	var jpegBytes bytes.Buffer
	require.NoError(t, jpeg.Encode(&jpegBytes, source, &jpeg.Options{Quality: 95}))
	encodedSource := jpegBytes.Bytes()
	decodedSource, err := jpeg.Decode(bytes.NewReader(encodedSource))
	require.NoError(t, err)

	crop := AvatarCrop{X: 0.31, Y: 0.22, Size: 0.4, Set: true}
	for orientation := uint16(1); orientation <= 8; orientation++ {
		t.Run(strconv.Itoa(int(orientation)), func(t *testing.T) {
			t.Parallel()
			input := addExifOrientation(encodedSource, orientation)
			actual, err := ProcessAvatar(bytes.NewReader(input), crop)
			require.NoError(t, err)

			oriented := orientImage(decodedSource, int(orientation))
			wantImage, err := cropAndResizeRegion(oriented, crop, 1, 256)
			require.NoError(t, err)
			var want bytes.Buffer
			require.NoError(t, jpeg.Encode(&want, wantImage, &jpeg.Options{Quality: 85}))
			wantDecoded, err := jpeg.Decode(bytes.NewReader(want.Bytes()))
			require.NoError(t, err)
			actualDecoded, err := jpeg.Decode(bytes.NewReader(actual))
			require.NoError(t, err)
			maxDifference := 0
			firstMismatch := ""
			for y := 0; y < 256; y++ {
				for x := 0; x < 256; x++ {
					wantR, wantG, wantB, _ := wantDecoded.At(x, y).RGBA()
					actualR, actualG, actualB, _ := actualDecoded.At(x, y).RGBA()
					redDifference := channelDifference(wantR, actualR)
					greenDifference := channelDifference(wantG, actualG)
					blueDifference := channelDifference(wantB, actualB)
					pixelDifference := max(redDifference, greenDifference, blueDifference)
					maxDifference = max(maxDifference, pixelDifference)
					if pixelDifference > 2 && firstMismatch == "" {
						firstMismatch = fmt.Sprintf("at (%d,%d), want %d/%d/%d, got %d/%d/%d", x, y, wantR>>8, wantG>>8, wantB>>8, actualR>>8, actualG>>8, actualB>>8)
					}
				}
			}
			assert.LessOrEqual(t, maxDifference, 2, "crop must match orienting the full image before cropping: %s", firstMismatch)
		})
	}
}

func channelDifference(a, b uint32) int {
	difference := int(a>>8) - int(b>>8)
	if difference < 0 {
		return -difference
	}
	return difference
}

func TestProcessAvatarWithoutCropKeepsCenteredBehavior(t *testing.T) {
	t.Parallel()
	imageData := image.NewRGBA(image.Rect(0, 0, 300, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 300; x++ {
			shade := color.RGBA{R: 20, A: 255}
			if x >= 100 && x < 200 {
				shade = color.RGBA{G: 240, A: 255}
			} else if x >= 200 {
				shade = color.RGBA{B: 240, A: 255}
			}
			imageData.Set(x, y, shade)
		}
	}
	result, err := ProcessAvatar(bytes.NewReader(encodeImagePNG(t, imageData)), AvatarCrop{})
	require.NoError(t, err)
	decoded, err := jpeg.Decode(bytes.NewReader(result))
	require.NoError(t, err)
	pixel, ok := color.RGBAModel.Convert(decoded.At(128, 128)).(color.RGBA)
	require.True(t, ok)
	assert.Greater(t, pixel.G, pixel.R)
	assert.Greater(t, pixel.G, pixel.B)
}

func TestProcessAvatarRejectsInvalidCrop(t *testing.T) {
	t.Parallel()
	imageBytes := encodeTestPNG(t, 100, 100)
	tests := []struct {
		name string
		crop AvatarCrop
	}{
		{name: "NaN", crop: AvatarCrop{X: math.NaN(), Y: 0, Size: 0.5, Set: true}},
		{name: "negative", crop: AvatarCrop{X: -0.1, Y: 0, Size: 0.5, Set: true}},
		{name: "outside", crop: AvatarCrop{X: 0.9, Y: 0.9, Size: 0.5, Set: true}},
		{name: "zero size", crop: AvatarCrop{X: 0, Y: 0, Size: 0, Set: true}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			_, err := ProcessAvatar(bytes.NewReader(imageBytes), test.crop)
			require.ErrorIs(t, err, ErrAvatarCropInvalid)
		})
	}
}

func quadrantImage(width, height int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	colors := [4]color.RGBA{{R: 240, A: 255}, {G: 240, A: 255}, {B: 240, A: 255}, {R: 240, G: 240, A: 255}}
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			index := 0
			if x >= width/2 {
				index++
			}
			if y >= height/2 {
				index += 2
			}
			img.Set(x, y, colors[index])
		}
	}
	return img
}

func encodeImagePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var output bytes.Buffer
	require.NoError(t, png.Encode(&output, img))
	return output.Bytes()
}
