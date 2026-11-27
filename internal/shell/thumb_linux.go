package shell

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The desktops share the small pictures they make of files, as the
// freedesktop Thumbnail Managing Standard says: a PNG in
// ~/.cache/thumbnails/<size>/ named by the MD5 of the file's URL, which
// notes in itself the URL and when the file was last written. One that is
// there and still true is used; one that is not is made, by gdk-pixbuf
// for the pictures it reads, else by the program the desktop names for
// the file's type (/usr/share/thumbnailers), and kept there for every
// other program.

// thumbSizes are the sizes the standard keeps, by their directories.
var thumbSizes = []struct {
	dir string
	px  int
}{{"normal", 128}, {"large", 256}, {"x-large", 512}, {"xx-large", 1024}}

func thumbCache() string {
	cache := os.Getenv("XDG_CACHE_HOME")
	if cache == "" {
		home, _ := os.UserHomeDir()
		cache = filepath.Join(home, ".cache")
	}
	return filepath.Join(cache, "thumbnails")
}

// thumbText reads the notes of a PNG: its tEXt chunks.
func thumbText(path string) map[string]string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var head [8]byte
	if _, err := f.Read(head[:]); err != nil || string(head[:]) != "\x89PNG\r\n\x1a\n" {
		return nil
	}
	out := map[string]string{}
	for {
		var h [8]byte
		if _, err := f.Read(h[:]); err != nil {
			return out
		}
		n := int64(binary.BigEndian.Uint32(h[:4]))
		kind := string(h[4:])
		switch kind {
		case "tEXt":
			if n > 1<<16 {
				return out
			}
			data := make([]byte, n)
			if _, err := f.Read(data); err != nil {
				return out
			}
			if k, v, ok := bytes.Cut(data, []byte{0}); ok {
				out[string(k)] = string(v)
			}
			n = 0
		case "IDAT", "IEND":
			return out
		}
		if _, err := f.Seek(n+4, 1); err != nil {
			return out
		}
	}
}

// withText puts notes into a PNG, after its header.
func withText(data []byte, notes [][2]string) []byte {
	const head = 8 + 8 + 13 + 4 // the signature and IHDR
	if len(data) < head {
		return data
	}
	out := append([]byte(nil), data[:head]...)
	for _, kv := range notes {
		body := append(append([]byte("tEXt"+kv[0]), 0), kv[1]...)
		out = binary.BigEndian.AppendUint32(out, uint32(len(body)-4))
		out = append(out, body...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
	}
	return append(out, data[head:]...)
}

// thumbnailer is a program that makes pictures of files of some types.
type thumbnailer struct {
	exec  string
	types map[string]bool
}

var thumbnailers struct {
	sync.Once
	list []thumbnailer
}

func thumbnailerFor(mime string) *thumbnailer {
	t := &thumbnailers
	t.Do(func() {
		for _, dir := range dataDirs() {
			files, _ := filepath.Glob(filepath.Join(dir, "thumbnailers", "*.thumbnailer"))
			for _, file := range files {
				th := thumbnailer{types: map[string]bool{}}
				try := ""
				for _, kv := range iniGroup(file, "Thumbnailer Entry") {
					switch kv[0] {
					case "Exec":
						th.exec = kv[1]
					case "TryExec":
						try = kv[1]
					case "MimeType":
						for _, m := range strings.Split(kv[1], ";") {
							if m != "" {
								th.types[m] = true
							}
						}
					}
				}
				if th.exec == "" || try != "" && look(try) == "" {
					continue
				}
				t.list = append(t.list, th)
			}
		}
	})
	for i := range t.list {
		if t.list[i].types[mime] {
			return &t.list[i]
		}
	}
	return nil
}

// make runs the thumbnailer on a file, for a picture of size pixels in a
// file it writes.
func (t *thumbnailer) make(path, out string, size int) error {
	var args []string
	for _, word := range strings.Fields(t.exec) {
		word = strings.ReplaceAll(word, "%%", "\x00")
		word = strings.ReplaceAll(word, "%i", path)
		word = strings.ReplaceAll(word, "%u", uriOfPath(path))
		word = strings.ReplaceAll(word, "%o", out)
		word = strings.ReplaceAll(word, "%s", strconv.Itoa(size))
		args = append(args, strings.ReplaceAll(word, "\x00", "%"))
	}
	if len(args) == 0 {
		return ErrUnsupported
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.WaitDelay = time.Second
	return cmd.Run()
}

func thumbnail(path string, px int) (*image.RGBA, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, ErrUnsupported
	}
	cache := thumbCache()
	if strings.HasPrefix(path, cache+"/") {
		// A thumbnail's thumbnail is itself.
		return loadPicture(path, px, false)
	}
	uri := uriOfPath(path)
	sum := md5.Sum([]byte(uri))
	name := hex.EncodeToString(sum[:]) + ".png"
	mtime := strconv.FormatInt(info.ModTime().Unix(), 10)
	at := len(thumbSizes) - 1
	for i, s := range thumbSizes {
		if s.px >= px {
			at = i
			break
		}
	}
	// One kept, of the size wanted or a larger: true while the file is as
	// it was when the picture was made.
	for i := at; i < len(thumbSizes); i++ {
		kept := filepath.Join(cache, thumbSizes[i].dir, name)
		if notes := thumbText(kept); notes != nil && notes["Thumb::MTime"] == mtime {
			if img, err := loadPicture(kept, px, false); err == nil {
				return img, nil
			}
		}
	}
	failed := filepath.Join(cache, "fail", "myfiles", name)
	if notes := thumbText(failed); notes != nil && notes["Thumb::MTime"] == mtime {
		return nil, ErrUnsupported
	}
	size := thumbSizes[at]
	notes := [][2]string{{"Thumb::URI", uri}, {"Thumb::MTime", mtime}, {"Software", "MyFiles"}}
	mime := typeOf(path)
	var img *image.RGBA
	if strings.HasPrefix(mime, "image/") {
		img, err = loadPicture(path, size.px, false)
	} else {
		err = ErrUnsupported
	}
	if err != nil {
		if th := thumbnailerFor(mime); th != nil {
			tmp := filepath.Join(os.TempDir(), "myfiles-thumb-"+strconv.Itoa(os.Getpid())+"-"+name)
			defer os.Remove(tmp)
			if err = th.make(path, tmp, size.px); err == nil {
				img, err = loadPicture(tmp, size.px, false)
			}
		}
	}
	if err != nil || img == nil {
		// Not tried again until the file changes.
		var buf bytes.Buffer
		if png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 1, 1))) == nil {
			writeThumb(failed, withText(buf.Bytes(), notes))
		}
		if err == nil {
			err = ErrUnsupported
		}
		return nil, err
	}
	// Kept for the next time, and for the other programs: unless the
	// file is a small picture itself, which is read as fast as its copy.
	if img.Rect.Dx() >= size.px/2 || img.Rect.Dy() >= size.px/2 || info.Size() > 256<<10 {
		var buf bytes.Buffer
		enc := png.Encoder{CompressionLevel: png.BestSpeed}
		if enc.Encode(&buf, img) == nil {
			writeThumb(filepath.Join(cache, size.dir, name), withText(buf.Bytes(), notes))
		}
	}
	return fitPicture(img, px), nil
}

// writeThumb writes a thumbnail's file whole: under another name first.
func writeThumb(path string, data []byte) {
	if os.MkdirAll(filepath.Dir(path), 0o700) != nil {
		return
	}
	tmp := path + "." + strconv.Itoa(os.Getpid()) + ".tmp"
	if os.WriteFile(tmp, data, 0o600) != nil || os.Rename(tmp, path) != nil {
		os.Remove(tmp)
	}
}

// fitPicture is a picture no wider or higher than px, in its proportions.
func fitPicture(img *image.RGBA, px int) *image.RGBA {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= px && h <= px {
		return img
	}
	nw, nh := px, px
	if w > h {
		nh = max(1, h*px/w)
	} else {
		nw = max(1, w*px/h)
	}
	out := image.NewRGBA(image.Rect(0, 0, nw, nh))
	// Averaged over the pixels each new one covers.
	for y := range nh {
		y0, y1 := y*h/nh, max((y+1)*h/nh, y*h/nh+1)
		for x := range nw {
			x0, x1 := x*w/nw, max((x+1)*w/nw, x*w/nw+1)
			var r, g, b, a, n uint32
			for sy := y0; sy < y1; sy++ {
				row := img.Pix[sy*img.Stride:]
				for sx := x0; sx < x1; sx++ {
					r += uint32(row[sx*4])
					g += uint32(row[sx*4+1])
					b += uint32(row[sx*4+2])
					a += uint32(row[sx*4+3])
					n++
				}
			}
			o := out.Pix[y*out.Stride+x*4:]
			o[0], o[1], o[2], o[3] = byte(r/n), byte(g/n), byte(b/n), byte(a/n)
		}
	}
	return out
}

var _ = errors.New
