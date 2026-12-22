package menu

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"regexp"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"canteenslots/internal/httpapi"
	"canteenslots/internal/storage"
)

var ImagePath = regexp.MustCompile("^/api/images/[A-Z2-7]{26}\\.jpg$")

func Upload(ctx context.Context, f storage.Table, w http.ResponseWriter, r *http.Request) {
	id := r.Header.Get("X-Action-ID")
	if !httpapi.UUID.MatchString(id) {
		menuError(w, 400, "INVALID_ACTION_ID")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<20))
	if err != nil {
		menuError(w, 413, "IMAGE_TOO_LARGE")
		return
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || (format != "jpeg" && format != "png" && format != "webp") || r.Header.Get("Content-Type") != "image/"+format {
		menuError(w, 415, "INVALID_IMAGE")
		return
	}
	if cfg.Width < 1 || cfg.Height < 1 || cfg.Width > 4096 || cfg.Height > 4096 || cfg.Height*cfg.Width > 8000000 {
		menuError(w, 413, "IMAGE_TOO_LARGE")
		return
	}
	path := "/api/images/" + rand.Text() + ".jpg"
	m := mutation{id, "menu.image", "IMAGE#" + path, fmt.Sprintf("image/%x", sha256.Sum256(raw))}
	if m.replay(ctx, f, w) {
		return
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		menuError(w, 415, "INVALID_IMAGE")
		return
	}
	// Flatten onto white and re-encode to strip metadata and bound the stored record.
	scale := max(512, cfg.Width, cfg.Height)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, cfg.Width*512/scale), max(1, cfg.Height*512/scale)))
	draw.Draw(dst, dst.Bounds(), image.White, image.Point{}, draw.Src)
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var data bytes.Buffer
	if jpeg.Encode(&data, dst, &jpeg.Options{Quality: 82}) != nil || data.Len() > 380*1024 {
		menuError(w, 413, "IMAGE_TOO_LARGE")
		return
	}
	row := storage.Key(m.target)
	row["data"] = &types.AttributeValueMemberB{Value: data.Bytes()}
	put := &types.Put{TableName: &f.Name, Item: row, ConditionExpression: aws.String("attribute_not_exists(pk)")}
	m.save(ctx, f, w, put, "Uploaded menu photo", map[string]string{"image": path})
}

func Photo(ctx context.Context, f storage.Table, w http.ResponseWriter, path string) {
	if !ImagePath.MatchString(path) {
		httpapi.Fail(w, 404, "Image not found")
		return
	}
	row, err := f.Read(ctx, "IMAGE#"+path)
	if err != nil {
		httpapi.Fail(w, 503, "Retry photo")
		return
	}
	if data, ok := row["data"].(*types.AttributeValueMemberB); ok {
		w.Header().Set("Content-Type", "image/jpeg")
		w.Write(data.Value)
		return
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	io.WriteString(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 160 100"><rect width="160" height="100" fill="#f6eee0"/><text x="80" y="55" text-anchor="middle" fill="#533">No photo</text></svg>`)
}
