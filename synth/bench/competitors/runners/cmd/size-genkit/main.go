package main

import (
	"context"

	"github.com/firebase/genkit/go/ai"
	"github.com/firebase/genkit/go/genkit"
)

func main() {
	ctx := context.Background()
	gk := genkit.Init(ctx)
	mdl := genkit.DefineModel(gk, "mock/size", &ai.ModelOptions{}, func(_ context.Context, _ *ai.ModelRequest, _ ai.ModelStreamCallback) (*ai.ModelResponse, error) {
		return &ai.ModelResponse{Message: ai.NewModelTextMessage("ok"), FinishReason: ai.FinishReasonStop}, nil
	})
	_, _ = genkit.Generate(ctx, gk, ai.WithModel(mdl), ai.WithPrompt("hi"))
}
