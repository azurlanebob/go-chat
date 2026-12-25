package main

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"image"
	"image/jpeg"
	_ "image/png"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/azurlanebob/go-chat/internal/config"
	"github.com/azurlanebob/go-chat/internal/director"
	"github.com/azurlanebob/go-chat/internal/domain"
	"github.com/azurlanebob/go-chat/internal/repository"
)

func main() {
	var npcFilter string
	flag.StringVar(&npcFilter, "npc", "", "Optional NPC ID filter (e.g. npc-innkeeper)")
	flag.Parse()

	cfg := config.Load()
	logger := slog.New(slog.NewJSONHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))

	if cfg.ComfyUIBaseURL == "" {
		logger.Error("seed_avatars.missing_comfyui_base_url")
		os.Exit(1)
	}
	r2 := repository.NewCloudflareR2Uploader(cfg.CloudflareAccountID, cfg.R2AccessKeyID, cfg.R2SecretAccessKey, cfg.R2BucketName, cfg.R2PublicURL)
	if !r2.Configured() {
		logger.Error("seed_avatars.missing_r2_credentials")
		os.Exit(1)
	}

	gen := director.NewComfyUIGenerator(
		cfg.ComfyUIBaseURL,
		cfg.ComfyUIClientID,
		time.Duration(cfg.ComfyUITimeoutSec)*time.Second,
		time.Second,
		2,
		logger,
	)

	wp := domain.DefaultMedievalWorldPack()
	for _, npc := range wp.EffectiveInitialResidents() {
		if npcFilter != "" && npc.ID != npcFilter {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 240*time.Second)
		res, err := gen.GenerateAvatar(ctx, director.AvatarGenerateRequest{
			NPCID:          npc.ID,
			Prompt:         npc.AppearanceSeedPrompt,
			NegativePrompt: wp.VisualPipeline.BaseNegative,
			Preset:         director.VisualPresetAvatar,
			Seed:           npc.VisualSeed,
			VisualPipeline: &wp.VisualPipeline,
		})
		cancel()
		if err != nil {
			logger.Error("seed_avatars.generate_failed", "npc_id", npc.ID, "error", err.Error())
			os.Exit(1)
		}

		jpegBytes, err := encodeAsJPEG(res.ImageBytes, 92)
		if err != nil {
			logger.Error("seed_avatars.jpeg_encode_failed", "npc_id", npc.ID, "error", err.Error())
			os.Exit(1)
		}

		objectKey := fmt.Sprintf("npcs/%s/0_initial.jpg", npc.ID)
		if idx := strings.Index(npc.AvatarURL, "/npcs/"); idx >= 0 {
			objectKey = strings.TrimLeft(npc.AvatarURL[idx+1:], "/")
		}

		upCtx, upCancel := context.WithTimeout(context.Background(), 30*time.Second)
		publicURL, err := r2.PutObject(upCtx, objectKey, "image/jpeg", jpegBytes)
		upCancel()
		if err != nil {
			logger.Error("seed_avatars.r2_upload_failed", "npc_id", npc.ID, "key", objectKey, "error", err.Error())
			os.Exit(1)
		}
		logger.Info("seed_avatars.updated",
			"npc_id", npc.ID,
			"object_key", objectKey,
			"public_url", publicURL,
			"bytes", len(jpegBytes),
		)
	}
}

func encodeAsJPEG(raw []byte, quality int) ([]byte, error) {
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
