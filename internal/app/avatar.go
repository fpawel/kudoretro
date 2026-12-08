package app

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"math"
	"time"

	"github.com/fpawel/kudoretro/internal/domain"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const maxAvatarPixels = 50_000_000

type Avatar struct {
	Image     []byte
	UpdatedAt time.Time
}

// AvatarCrop задаёт обрезку в долях ориентированного изображения: X и Y от ширины и высоты, Size от короткой стороны. Set=false означает обрезку по центру.
type AvatarCrop struct {
	X, Y, Size float64
	Set        bool
}

type AvatarRepository interface {
	SaveAvatar(context.Context, domain.ID, domain.ID, []byte, time.Time) error
	FindAvatar(context.Context, domain.ID, domain.ID) (Avatar, error)
	DeleteAvatar(context.Context, domain.ID, domain.ID) error
}

type AvatarService struct {
	teams      TeamService
	repository AvatarRepository
}

func NewAvatarService(teams TeamService, repository AvatarRepository) AvatarService {
	return AvatarService{teams: teams, repository: repository}
}

func (s AvatarService) Upload(ctx context.Context, teamID, memberID domain.ID, source io.Reader, crop AvatarCrop) error {
	if _, err := s.teams.ValidateMemberSession(ctx, teamID, memberID); err != nil {
		return err
	}
	imageData, err := ProcessAvatar(source, crop)
	if err != nil {
		return err
	}
	if err := s.repository.SaveAvatar(ctx, teamID, memberID, imageData, time.Now().UTC()); err != nil {
		return fmt.Errorf("save member avatar: %w", err)
	}
	return nil
}

func (s AvatarService) Get(ctx context.Context, teamID, memberID domain.ID) (Avatar, error) {
	return s.repository.FindAvatar(ctx, teamID, memberID)
}

func (s AvatarService) Delete(ctx context.Context, teamID, memberID domain.ID) error {
	if err := s.repository.DeleteAvatar(ctx, teamID, memberID); err != nil {
		return fmt.Errorf("delete member avatar: %w", err)
	}
	return nil
}

// ProcessAvatar обрезает исходное изображение, ориентирует результат и сохраняет JPEG без метаданных.
func ProcessAvatar(source io.Reader, crop AvatarCrop) ([]byte, error) {
	data, err := io.ReadAll(source)
	if err != nil {
		return nil, ErrAvatarUnreadable
	}
	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, ErrAvatarUnreadable
	}
	switch format {
	case "jpeg", "png", "webp":
	default:
		return nil, ErrAvatarUnsupportedFormat
	}
	if config.Width < 1 || config.Height < 1 || int64(config.Width) > maxAvatarPixels/int64(config.Height) {
		return nil, ErrAvatarTooLarge
	}
	decoded, decodedFormat, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, ErrAvatarUnreadable
	}
	if decodedFormat != format {
		return nil, ErrAvatarUnreadable
	}
	orientation := jpegOrientation(data)
	var imageData image.Image
	if crop.Set {
		imageData, err = cropAndResizeRegion(decoded, crop, orientation, 256)
		if err != nil {
			return nil, err
		}
	} else {
		imageData = cropAndResize(decoded, 256)
	}
	imageData = orientImage(imageData, orientation)
	var output bytes.Buffer
	if err := jpeg.Encode(&output, imageData, &jpeg.Options{Quality: 85}); err != nil {
		return nil, fmt.Errorf("encode avatar JPEG: %w", err)
	}
	return output.Bytes(), nil
}

func cropAndResizeRegion(src image.Image, crop AvatarCrop, orientation, size int) (*image.RGBA, error) {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if orientation < 1 || orientation > 8 {
		orientation = 1
	}
	orientedWidth, orientedHeight := width, height
	if orientation >= 5 {
		orientedWidth, orientedHeight = height, width
	}
	region, err := cropBounds(orientedWidth, orientedHeight, crop)
	if err != nil {
		return nil, err
	}
	region = orientedRegionToSource(region, width, height, orientation).Add(bounds.Min)
	resized := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(resized, resized.Bounds(), rgbaImageView{Image: src}, region, xdraw.Over, nil)
	return resized, nil
}

// rgbaImageView даёт масштабированию те же 8-битные цвета, что и промежуточный RGBA при полной ориентации.
type rgbaImageView struct {
	image.Image
}

func (rgbaImageView) ColorModel() color.Model {
	return color.RGBAModel
}

func (src rgbaImageView) At(x, y int) color.Color {
	return color.RGBAModel.Convert(src.Image.At(x, y))
}

func cropBounds(width, height int, crop AvatarCrop) (image.Rectangle, error) {
	shortSide := min(width, height)
	values := []float64{crop.X, crop.Y, crop.Size}
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return image.Rectangle{}, ErrAvatarCropInvalid
		}
	}
	if crop.X < 0 || crop.X > 1 || crop.Y < 0 || crop.Y > 1 || crop.Size <= 0 || crop.Size > 1.005 {
		return image.Rectangle{}, ErrAvatarCropInvalid
	}
	x := crop.X * float64(width)
	y := crop.Y * float64(height)
	square := crop.Size * float64(shortSide)
	tolerance := 0.005
	if x+square > float64(width)*(1+tolerance) || y+square > float64(height)*(1+tolerance) {
		return image.Rectangle{}, ErrAvatarCropInvalid
	}
	if square > float64(shortSide) {
		square = float64(shortSide)
	}
	pixels := int(math.Round(square))
	if pixels < 1 {
		return image.Rectangle{}, ErrAvatarCropInvalid
	}
	xPixel := int(math.Round(x))
	yPixel := int(math.Round(y))
	xPixel = min(max(xPixel, 0), width-pixels)
	yPixel = min(max(yPixel, 0), height-pixels)
	return image.Rect(xPixel, yPixel, xPixel+pixels, yPixel+pixels), nil
}

func orientedRegionToSource(region image.Rectangle, sourceWidth, sourceHeight, orientation int) image.Rectangle {
	x0, y0, x1, y1 := region.Min.X, region.Min.Y, region.Max.X, region.Max.Y
	switch orientation {
	case 2:
		return image.Rect(sourceWidth-x1, y0, sourceWidth-x0, y1)
	case 3:
		return image.Rect(sourceWidth-x1, sourceHeight-y1, sourceWidth-x0, sourceHeight-y0)
	case 4:
		return image.Rect(x0, sourceHeight-y1, x1, sourceHeight-y0)
	case 5:
		return image.Rect(y0, x0, y1, x1)
	case 6:
		return image.Rect(y0, sourceHeight-x1, y1, sourceHeight-x0)
	case 7:
		return image.Rect(sourceWidth-y1, sourceHeight-x1, sourceWidth-y0, sourceHeight-x0)
	case 8:
		return image.Rect(sourceWidth-y1, x0, sourceWidth-y0, x1)
	default:
		return region
	}
}

func cropAndResize(src image.Image, size int) *image.RGBA {
	bounds := src.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	square := min(width, height)
	x := bounds.Min.X + (width-square)/2
	y := bounds.Min.Y + (height-square)/2
	cropped := image.NewRGBA(image.Rect(0, 0, square, square))
	draw.Draw(cropped, cropped.Bounds(), src, image.Pt(x, y), draw.Src)
	resized := image.NewRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(resized, resized.Bounds(), cropped, cropped.Bounds(), xdraw.Over, nil)
	return resized
}

func orientImage(src image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return src
	}
	srcBounds := src.Bounds()
	width, height := srcBounds.Dx(), srcBounds.Dy()
	rotated := orientation >= 5
	dstWidth, dstHeight := width, height
	if rotated {
		dstWidth, dstHeight = height, width
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstWidth, dstHeight))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = width - 1 - x
			case 3:
				dx, dy = width-1-x, height-1-y
			case 4:
				dy = height - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = height-1-y, x
			case 7:
				dx, dy = height-1-y, width-1-x
			case 8:
				dx, dy = y, width-1-x
			}
			dst.Set(dx, dy, src.At(srcBounds.Min.X+x, srcBounds.Min.Y+y))
		}
	}
	return dst
}

func jpegOrientation(data []byte) int {
	if len(data) < 4 || data[0] != 0xff || data[1] != 0xd8 {
		return 1
	}
	for offset := 2; offset+4 <= len(data); {
		if data[offset] != 0xff {
			return 1
		}
		marker := data[offset+1]
		offset += 2
		if marker == 0xd9 || marker == 0xda || marker == 0x01 || marker >= 0xd0 && marker <= 0xd7 {
			return 1
		}
		segmentLength := int(binary.BigEndian.Uint16(data[offset : offset+2]))
		if segmentLength < 2 || offset+segmentLength > len(data) {
			return 1
		}
		segment := data[offset+2 : offset+segmentLength]
		if marker == 0xe1 && bytes.HasPrefix(segment, []byte("Exif\x00\x00")) {
			if orientation := exifOrientation(segment[6:]); orientation != 0 {
				return orientation
			}
		}
		offset += segmentLength
	}
	return 1
}

func exifOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 0
	}
	order := binary.ByteOrder(binary.LittleEndian)
	if bytes.Equal(tiff[:2], []byte("MM")) {
		order = binary.BigEndian
	} else if !bytes.Equal(tiff[:2], []byte("II")) {
		return 0
	}
	if order.Uint16(tiff[2:4]) != 42 {
		return 0
	}
	ifdOffset := int(order.Uint32(tiff[4:8]))
	if ifdOffset < 0 || ifdOffset+2 > len(tiff) {
		return 0
	}
	count := int(order.Uint16(tiff[ifdOffset : ifdOffset+2]))
	for index := 0; index < count; index++ {
		entry := ifdOffset + 2 + index*12
		if entry+12 > len(tiff) {
			return 0
		}
		if order.Uint16(tiff[entry:entry+2]) == 0x0112 && order.Uint16(tiff[entry+2:entry+4]) == 3 && order.Uint32(tiff[entry+4:entry+8]) >= 1 {
			return int(order.Uint16(tiff[entry+8 : entry+10]))
		}
	}
	return 0
}
