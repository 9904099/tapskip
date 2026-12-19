package native

import (
	"encoding/binary"
)

// ScaleCaptureSize computes H.264-compatible even output dimensions bounded by
// maxEdge while preserving aspect ratio.
func ScaleCaptureSize(rawW, rawH, maxEdge int) (outW, outH int) {
	if rawW < 2 {
		rawW = 2
	}
	if rawH < 2 {
		rawH = 2
	}
	if maxEdge <= 0 {
		maxEdge = 1920
	} else if maxEdge < 320 {
		maxEdge = 320
	} else if maxEdge > 4096 {
		maxEdge = 4096
	}
	scale := 1.0
	if longest := max(rawW, rawH); longest > maxEdge {
		scale = float64(maxEdge) / float64(longest)
	}
	outW = max(2, int(float64(rawW)*scale+1e-9)&^1)
	outH = max(2, int(float64(rawH)*scale+1e-9)&^1)
	return outW, outH
}

// WindowCropOffset maps the shadow-free DWM extended frame rectangle onto a
// PrintWindow buffer whose origin (0, 0) corresponds to GetWindowRect.
func WindowCropOffset(winRect, frameRect Rect) (cropX, cropY, cropW, cropH int) {
	if winRect.Width <= 0 || winRect.Height <= 0 {
		return 0, 0, max(2, frameRect.Width), max(2, frameRect.Height)
	}
	if frameRect.Width <= 0 || frameRect.Height <= 0 {
		return 0, 0, winRect.Width, winRect.Height
	}
	cropX = frameRect.Left - winRect.Left
	cropY = frameRect.Top - winRect.Top
	cropW = frameRect.Width
	cropH = frameRect.Height
	if cropX < 0 {
		cropW += cropX
		cropX = 0
	}
	if cropY < 0 {
		cropH += cropY
		cropY = 0
	}
	if cropX+cropW > winRect.Width {
		cropW = winRect.Width - cropX
	}
	if cropY+cropH > winRect.Height {
		cropH = winRect.Height - cropY
	}
	if cropW < 2 || cropH < 2 {
		return 0, 0, winRect.Width, winRect.Height
	}
	return cropX, cropY, cropW, cropH
}

// ForceOpaqueBGRAAndCheckNonBlank sets the alpha byte of every 32-bit BGRA
// pixel to 0xFF (Win32 GDI leaves it 0x00, which WebCodecs/Canvas otherwise
// treats as transparent) and reports whether any pixel has non-zero RGB.
func ForceOpaqueBGRAAndCheckNonBlank(pix []byte) bool {
	n := len(pix) &^ 3
	var rgbAcc uint64
	i := 0
	for ; i+8 <= n; i += 8 {
		v := binary.LittleEndian.Uint64(pix[i : i+8])
		rgbAcc |= v & 0x00ffffff00ffffff
		binary.LittleEndian.PutUint64(pix[i:i+8], v|0xff000000ff000000)
	}
	for ; i+4 <= n; i += 4 {
		v := binary.LittleEndian.Uint32(pix[i : i+4])
		rgbAcc |= uint64(v & 0x00ffffff)
		binary.LittleEndian.PutUint32(pix[i:i+4], v|0xff000000)
	}
	return rgbAcc != 0
}
