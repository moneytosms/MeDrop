package core

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const (
	picturesDirName       = "pictures"
	pictureMaxInputBytes  = 8 << 20
	pictureMaxDim         = 8000
	pictureMaxPixels      = 40_000_000
	pictureLongSide       = 1024
	pictureMaxStoredBytes = 400_000
	pictureDefaultQuality = 82
)

var (
	errPictureTooLarge = errors.New("picture exceeds 8 MB limit")
	errPictureInvalid  = errors.New("invalid or unsupported picture")

	// Decode at most one image at a time across the process to bound memory.
	pictureDecodeMu sync.Mutex
)

type selfPictures struct {
	Wallpaper string `json:"wallpaper,omitempty"`
	Chosen    string `json:"chosen,omitempty"`
}

func (sp selfPictures) active() string {
	if sp.Chosen != "" {
		return sp.Chosen
	}
	return sp.Wallpaper
}

func (sp selfPictures) activeFile() string {
	if sp.Chosen != "" {
		return "self-chosen.jpg"
	}
	if sp.Wallpaper != "" {
		return "self-wallpaper.jpg"
	}
	return ""
}

func validPictureVersion(s string) bool {
	if len(s) != 16 || s != strings.ToLower(s) {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func validPictureFileName(name string) bool {
	if name == "self-wallpaper.jpg" || name == "self-chosen.jpg" {
		return true
	}
	if pin, ok := strings.CutSuffix(name, "-remote.jpg"); ok {
		return validReceivingFingerprint(pin)
	}
	if pin, ok := strings.CutSuffix(name, "-custom.jpg"); ok {
		return validReceivingFingerprint(pin)
	}
	return false
}

func processPicture(raw []byte) ([]byte, string, error) {
	if len(raw) == 0 {
		return nil, "", errPictureInvalid
	}
	if len(raw) > pictureMaxInputBytes {
		return nil, "", errPictureTooLarge
	}
	pictureDecodeMu.Lock()
	defer pictureDecodeMu.Unlock()

	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png") {
		return nil, "", errPictureInvalid
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > pictureMaxDim || cfg.Height > pictureMaxDim {
		return nil, "", errPictureInvalid
	}
	if int64(cfg.Width)*int64(cfg.Height) > pictureMaxPixels {
		return nil, "", errPictureInvalid
	}
	img, decodedFormat, err := image.Decode(bytes.NewReader(raw))
	if err != nil || decodedFormat != format {
		return nil, "", errPictureInvalid
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 || w > pictureMaxDim || h > pictureMaxDim || int64(w)*int64(h) > pictureMaxPixels {
		return nil, "", errPictureInvalid
	}

	scaled := scaleDownLongSide(img, pictureLongSide)
	if format == "jpeg" {
		if orient := jpegOrientation(raw); orient != 1 {
			scaled = applyOrientation(scaled, orient)
		}
	}
	encoded, err := encodeJPEGUnderLimit(scaled, pictureMaxStoredBytes)
	if err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(encoded)
	return encoded, hex.EncodeToString(sum[:8]), nil
}

func fitLongSide(w, h, maxSide int) (int, int) {
	if w <= maxSide && h <= maxSide {
		return w, h
	}
	if w >= h {
		nh := max(1, (h*maxSide+w/2)/w)
		return maxSide, nh
	}
	nw := max(1, (w*maxSide+h/2)/h)
	return nw, maxSide
}

// scaleDownLongSide scales src down to fit within maxSide using a small box
// filter (up to 4x4 samples per destination pixel) and composites onto black.
func scaleDownLongSide(src image.Image, maxSide int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := fitLongSide(sw, sh, maxSide)
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	if dw == sw && dh == sh {
		for y := 0; y < dh; y++ {
			for x := 0; x < dw; x++ {
				dst.SetRGBA(x, y, opaqueRGBA(src.At(b.Min.X+x, b.Min.Y+y)))
			}
		}
		return dst
	}
	for y := 0; y < dh; y++ {
		sy0 := float64(y) * float64(sh) / float64(dh)
		sy1 := float64(y+1) * float64(sh) / float64(dh)
		ny := max(1, min(4, int(sy1-sy0+0.999)))
		for x := 0; x < dw; x++ {
			sx0 := float64(x) * float64(sw) / float64(dw)
			sx1 := float64(x+1) * float64(sw) / float64(dw)
			nx := max(1, min(4, int(sx1-sx0+0.999)))
			var sr, sg, sb uint32
			for iy := 0; iy < ny; iy++ {
				sy := b.Min.Y + min(sh-1, int(sy0+(float64(iy)+0.5)*(sy1-sy0)/float64(ny)))
				for ix := 0; ix < nx; ix++ {
					sx := b.Min.X + min(sw-1, int(sx0+(float64(ix)+0.5)*(sx1-sx0)/float64(nx)))
					c := opaqueRGBA(src.At(sx, sy))
					sr += uint32(c.R)
					sg += uint32(c.G)
					sb += uint32(c.B)
				}
			}
			n := uint32(nx * ny)
			dst.SetRGBA(x, y, color.RGBA{R: uint8(sr / n), G: uint8(sg / n), B: uint8(sb / n), A: 255})
		}
	}
	return dst
}

func opaqueRGBA(c color.Color) color.RGBA {
	r, g, b, _ := c.RGBA()
	return color.RGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 255}
}

// jpegOrientation reads the EXIF orientation tag (1-8) from a JPEG's APP1
// segment. Any missing, malformed, or out-of-range value returns 1.
func jpegOrientation(raw []byte) int {
	if len(raw) < 4 || raw[0] != 0xFF || raw[1] != 0xD8 {
		return 1
	}
	pos := 2
	for pos < len(raw) {
		if raw[pos] != 0xFF {
			return 1
		}
		for pos < len(raw) && raw[pos] == 0xFF {
			pos++
		}
		if pos >= len(raw) {
			return 1
		}
		marker := raw[pos]
		pos++
		if marker == 0xD9 || marker == 0xDA { // EOI or SOS
			return 1
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) { // TEM / RSTn
			continue
		}
		if pos+2 > len(raw) {
			return 1
		}
		segLen := int(binary.BigEndian.Uint16(raw[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(raw) {
			return 1
		}
		seg := raw[pos+2 : pos+segLen]
		pos += segLen
		if marker == 0xE1 && bytes.HasPrefix(seg, []byte("Exif\x00\x00")) {
			return parseTIFFOrientation(seg[6:])
		}
	}
	return 1
}

func parseTIFFOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	var bo binary.ByteOrder
	switch {
	case tiff[0] == 'I' && tiff[1] == 'I':
		bo = binary.LittleEndian
	case tiff[0] == 'M' && tiff[1] == 'M':
		bo = binary.BigEndian
	default:
		return 1
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return 1
	}
	ifd := uint64(bo.Uint32(tiff[4:8]))
	if ifd < 8 || ifd+2 > uint64(len(tiff)) {
		return 1
	}
	count := uint64(bo.Uint16(tiff[ifd : ifd+2]))
	for i := uint64(0); i < count; i++ {
		off := ifd + 2 + i*12
		if off+12 > uint64(len(tiff)) {
			return 1
		}
		if bo.Uint16(tiff[off:off+2]) != 0x0112 {
			continue
		}
		if bo.Uint16(tiff[off+2:off+4]) != 3 || bo.Uint32(tiff[off+4:off+8]) != 1 {
			return 1
		}
		v := int(bo.Uint16(tiff[off+8 : off+10]))
		if v >= 1 && v <= 8 {
			return v
		}
		return 1
	}
	return 1
}

func applyOrientation(src *image.RGBA, orientation int) *image.RGBA {
	if orientation <= 1 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	var dst *image.RGBA
	if orientation >= 5 {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	} else {
		dst = image.NewRGBA(image.Rect(0, 0, w, h))
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			var dx, dy int
			switch orientation {
			case 2:
				dx, dy = w-1-x, y
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dx, dy = x, h-1-y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			dst.SetRGBA(dx, dy, src.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
	return dst
}

func encodeJPEGUnderLimit(img image.Image, limit int) ([]byte, error) {
	var buf bytes.Buffer
	tryEncode := func(target image.Image, quality int) ([]byte, bool) {
		buf.Reset()
		if err := jpeg.Encode(&buf, target, &jpeg.Options{Quality: quality}); err != nil {
			return nil, false
		}
		if buf.Len() < limit {
			return bytes.Clone(buf.Bytes()), true
		}
		return nil, false
	}
	for _, q := range []int{pictureDefaultQuality, 72, 62, 52, 42, 32, 22, 12} {
		if out, ok := tryEncode(img, q); ok {
			return out, nil
		}
	}
	for _, side := range []int{768, 512, 256} {
		smaller := scaleDownLongSide(img, side)
		for _, q := range []int{62, 42, 22, 12} {
			if out, ok := tryEncode(smaller, q); ok {
				return out, nil
			}
		}
	}
	return nil, errors.New("could not fit picture under size limit")
}

func (d *daemon) picturesDir() (string, error) {
	if d.dir == "" {
		return "", errors.New("state directory unavailable")
	}
	dir := filepath.Join(d.dir, picturesDirName)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", errors.New("pictures directory must be a real directory")
	}
	return dir, nil
}

func (d *daemon) writePictureFile(name string, data []byte) error {
	if !validPictureFileName(name) {
		return errors.New("invalid picture file name")
	}
	dir, err := d.picturesDir()
	if err != nil {
		return err
	}
	target := filepath.Join(dir, name)
	f, err := os.CreateTemp(dir, ".pending-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, target)
}

func (d *daemon) readPictureFile(name string) ([]byte, error) {
	if !validPictureFileName(name) || d.dir == "" {
		return nil, os.ErrNotExist
	}
	dir := filepath.Join(d.dir, picturesDirName)
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, os.ErrNotExist
	}
	path := filepath.Join(dir, name)
	fi, err := os.Lstat(path)
	if err != nil || !fi.Mode().IsRegular() {
		return nil, os.ErrNotExist
	}
	return os.ReadFile(path)
}

func (d *daemon) removePictureFile(name string) {
	if !validPictureFileName(name) || d.dir == "" {
		return
	}
	_ = os.Remove(filepath.Join(d.dir, picturesDirName, name))
}

func (d *daemon) removePeerPictureFiles(pin string) {
	d.removePictureFile(pin + "-remote.jpg")
	d.removePictureFile(pin + "-custom.jpg")
}

func readPictureBody(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(15 * time.Second))
	raw, err := io.ReadAll(io.LimitReader(r.Body, pictureMaxInputBytes+1))
	if err != nil {
		return nil, http.StatusBadRequest
	}
	if len(raw) > pictureMaxInputBytes {
		return nil, http.StatusRequestEntityTooLarge
	}
	return raw, 0
}

func writePictureResponse(w http.ResponseWriter, data []byte, version string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if version != "" {
		w.Header().Set("X-Picture-Version", version)
	}
	_, _ = w.Write(data)
}

func peerDisplayPicture(p Peer) string {
	if p.CustomPicture != "" {
		return p.CustomPicture
	}
	return p.RemotePicture
}

func peerPictureFile(p Peer) (file, version string) {
	if p.CustomPicture != "" {
		return p.Fingerprint + "-custom.jpg", p.CustomPicture
	}
	if p.RemotePicture != "" {
		return p.Fingerprint + "-remote.jpg", p.RemotePicture
	}
	return "", ""
}

func (d *daemon) controlSelfPicture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	switch r.Method {
	case http.MethodPut:
		q := r.URL.Query()
		source := q.Get("source")
		if len(q) != 1 || (source != "wallpaper" && source != "chosen") {
			http.Error(w, "source must be wallpaper or chosen", http.StatusBadRequest)
			return
		}
		raw, status := readPictureBody(w, r)
		if status != 0 {
			http.Error(w, "invalid picture upload", status)
			return
		}
		jpegBytes, version, err := processPicture(raw)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errPictureTooLarge) {
				code = http.StatusRequestEntityTooLarge
			}
			http.Error(w, err.Error(), code)
			return
		}
		file := "self-wallpaper.jpg"
		if source == "chosen" {
			file = "self-chosen.jpg"
		}
		if err := d.writePictureFile(file, jpegBytes); err != nil {
			http.Error(w, "could not save picture", http.StatusInternalServerError)
			return
		}
		d.mu.Lock()
		old := d.data.Config.SelfPictures
		if source == "chosen" {
			d.data.Config.SelfPictures.Chosen = version
		} else {
			d.data.Config.SelfPictures.Wallpaper = version
		}
		if err := d.save(); err != nil {
			d.data.Config.SelfPictures = old
			d.mu.Unlock()
			http.Error(w, "could not save picture state", http.StatusInternalServerError)
			return
		}
		active := d.data.Config.SelfPictures.active()
		d.mu.Unlock()
		emit(w, struct {
			Picture string `json:"picture"`
			Source  string `json:"source"`
			Version string `json:"version"`
		}{active, source, version})
	case http.MethodDelete:
		q := r.URL.Query()
		if len(q) > 1 || (len(q) == 1 && q.Get("source") != "chosen") {
			http.Error(w, "invalid picture delete request", http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		old := d.data.Config.SelfPictures
		d.data.Config.SelfPictures.Chosen = ""
		if old.Chosen != "" {
			if err := d.save(); err != nil {
				d.data.Config.SelfPictures = old
				d.mu.Unlock()
				http.Error(w, "could not save picture state", http.StatusInternalServerError)
				return
			}
		}
		active := d.data.Config.SelfPictures.active()
		d.mu.Unlock()
		d.removePictureFile("self-chosen.jpg")
		emit(w, struct {
			Picture string `json:"picture"`
		}{active})
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (d *daemon) controlSelfPictureSharing(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.ForceQuery || r.URL.RawQuery != "" {
		http.Error(w, "invalid picture sharing request", http.StatusBadRequest)
		return
	}
	var q struct {
		On *bool `json:"on"`
	}
	if !decode(w, r, &q) {
		return
	}
	if q.On == nil {
		http.Error(w, "invalid payload", http.StatusBadRequest)
		return
	}
	d.mu.Lock()
	old := d.data.Config.PictureSharingOff
	d.data.Config.PictureSharingOff = !*q.On
	if old != d.data.Config.PictureSharingOff {
		if err := d.save(); err != nil {
			d.data.Config.PictureSharingOff = old
			d.mu.Unlock()
			http.Error(w, "could not save picture sharing setting", http.StatusInternalServerError)
			return
		}
	}
	d.mu.Unlock()
	emit(w, struct {
		On bool `json:"on"`
	}{*q.On})
}

func (d *daemon) controlPeerPicture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	q := r.URL.Query()
	pin := q.Get("fingerprint")
	if len(q) != 1 || !validReceivingFingerprint(pin) {
		http.Error(w, "invalid fingerprint", http.StatusBadRequest)
		return
	}
	switch r.Method {
	case http.MethodPut:
		if _, ok := d.peerByFingerprint(pin); !ok {
			http.Error(w, "paired device not found", http.StatusNotFound)
			return
		}
		raw, status := readPictureBody(w, r)
		if status != 0 {
			http.Error(w, "invalid picture upload", status)
			return
		}
		jpegBytes, version, err := processPicture(raw)
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errPictureTooLarge) {
				code = http.StatusRequestEntityTooLarge
			}
			http.Error(w, err.Error(), code)
			return
		}
		file := pin + "-custom.jpg"
		if err := d.writePictureFile(file, jpegBytes); err != nil {
			http.Error(w, "could not save picture", http.StatusInternalServerError)
			return
		}
		d.mu.Lock()
		name, p, ok := d.findPeerByFingerprintLocked(pin)
		if !ok {
			d.mu.Unlock()
			d.removePictureFile(file)
			http.Error(w, "paired device not found", http.StatusNotFound)
			return
		}
		old := p
		p.CustomPicture = version
		d.data.Peers[name] = p
		if err := d.save(); err != nil {
			d.data.Peers[name] = old
			d.mu.Unlock()
			http.Error(w, "could not save picture state", http.StatusInternalServerError)
			return
		}
		d.mu.Unlock()
		emit(w, struct {
			Fingerprint string `json:"fingerprint"`
			Picture     string `json:"picture"`
		}{pin, version})
	case http.MethodDelete:
		d.mu.Lock()
		name, p, ok := d.findPeerByFingerprintLocked(pin)
		if !ok {
			d.mu.Unlock()
			http.Error(w, "paired device not found", http.StatusNotFound)
			return
		}
		old := p
		p.CustomPicture = ""
		if old.CustomPicture != "" {
			d.data.Peers[name] = p
			if err := d.save(); err != nil {
				d.data.Peers[name] = old
				d.mu.Unlock()
				http.Error(w, "could not save picture state", http.StatusInternalServerError)
				return
			}
		}
		active := peerDisplayPicture(p)
		d.mu.Unlock()
		d.removePictureFile(pin + "-custom.jpg")
		emit(w, struct {
			Fingerprint string `json:"fingerprint"`
			Picture     string `json:"picture"`
		}{pin, active})
	default:
		w.Header().Set("Allow", "PUT, DELETE")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (d *daemon) controlPicture(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	pin := q.Get("fingerprint")
	if len(q) != 1 || !validReceivingFingerprint(pin) {
		http.Error(w, "invalid fingerprint", http.StatusBadRequest)
		return
	}
	var file, version string
	if pin == d.ownPin() {
		d.mu.Lock()
		file = d.data.Config.SelfPictures.activeFile()
		version = d.data.Config.SelfPictures.active()
		d.mu.Unlock()
	} else {
		p, ok := d.peerByFingerprint(pin)
		if !ok {
			http.Error(w, "picture not found", http.StatusNotFound)
			return
		}
		file, version = peerPictureFile(p)
	}
	if file == "" {
		http.Error(w, "picture not found", http.StatusNotFound)
		return
	}
	data, err := d.readPictureFile(file)
	if err != nil {
		http.Error(w, "picture not found", http.StatusNotFound)
		return
	}
	writePictureResponse(w, data, version)
}
