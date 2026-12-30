package mcpserver

import (
	"bytes"
	"context"
	"fmt"

	"github.com/cbspire/piper/internal/compact"
	"github.com/cbspire/piper/internal/store"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type screenshotIn struct {
	ID string `json:"id" jsonschema:"id of the comparison"`
	compact.ShotQuery
}

func (t *tools) getScreenshot(ctx context.Context, _ *mcp.CallToolRequest, in screenshotIn) (*mcp.CallToolResult, compact.Shot, error) {
	img, out, err := compact.Screenshot(ctx, t.cfg.Store, in.ID, in.ShotQuery)
	if err != nil {
		return nil, out, err
	}
	var b bytes.Buffer
	if err := store.EncodePNG(&b, img); err != nil {
		return nil, out, err
	}
	caption := fmt.Sprintf("%s, %.0f×%.0f CSS px at %.0f,%.0f, %.2f image px for each", out.Image, out.Rect.W, out.Rect.H, out.Rect.X, out.Rect.Y, out.Scale)
	return &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: caption}, &mcp.ImageContent{MIMEType: "image/png", Data: b.Bytes()},
	}}, out, nil
}
