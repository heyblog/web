package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humagin"
	"github.com/gin-gonic/gin"
	"github.com/swaggest/swgui/v5emb"

	"heyblog-api/internal/platform/config"
)

type Router struct {
	// Engine hosts the combined contract for in-process tests only.
	*gin.Engine
	Auth, Web, External *gin.Engine
	Internal            *InternalRouter
	API                 huma.API
}

// InternalRouter uses a separate, smaller route table for proxy traffic.
// Nginx always overwrites the marker. Its presence can only reduce access.
type InternalRouter struct {
	Direct, Ingress *gin.Engine
}

func (r *InternalRouter) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	if req.Header.Values("X-HeyBlog-Ingress") != nil {
		r.Ingress.ServeHTTP(w, req)
		return
	}
	r.Direct.ServeHTTP(w, req)
}

type routeAdapter struct {
	huma.Adapter
	listeners map[listenerKind][]huma.Adapter
}

func (a routeAdapter) Handle(op *huma.Operation, handler func(huma.Context)) {
	a.Adapter.Handle(op, handler)
	target, _ := op.Metadata[exposureKey].(listenerKind)
	for _, listener := range a.listeners[target] {
		listener.Handle(op, handler)
	}
}

func newContractAPI(router *Router, logger *slog.Logger, middleware ...gin.HandlerFunc) huma.API {
	jsonFormat := huma.Format{
		Marshal: func(writer io.Writer, value any) error {
			body, err := json.Marshal(value)
			if err != nil {
				return err
			}
			_, err = writer.Write(body)
			return err
		},
		Unmarshal: func(data []byte, value any) error {
			decoder := json.NewDecoder(bytes.NewReader(data))
			decoder.DisallowUnknownFields()
			if err := decoder.Decode(value); err != nil {
				return err
			}
			var extra any
			if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
				if err == nil {
					return errors.New("multiple JSON documents are not allowed")
				}
				return err
			}
			return nil
		},
	}
	contract := huma.Config{
		OpenAPI: &huma.OpenAPI{
			OpenAPI: "3.1.0",
			Info: &huma.Info{
				Title:   "HeyBlog API",
				Version: "1.0.0",
			},
			Components: &huma.Components{SecuritySchemes: securitySchemes()},
		},
		Formats: map[string]huma.Format{
			"application/json":         jsonFormat,
			"application/problem+json": jsonFormat,
		},
		DefaultFormat:                "application/json",
		RejectUnknownQueryParameters: false,
	}
	adapter := func(engine *gin.Engine) huma.Adapter {
		return humagin.NewWithGroup(engine, engine.Group("", middleware...), huma.Config{}).Adapter()
	}
	direct := adapter(router.Internal.Direct)
	api := huma.NewAPI(contract, routeAdapter{
		Adapter: humagin.New(router.Engine, huma.Config{}).Adapter(),
		listeners: map[listenerKind][]huma.Adapter{
			authListener:     {adapter(router.Auth)},
			webListener:      {adapter(router.Web)},
			externalListener: {adapter(router.External)},
			internalListener: {direct, adapter(router.Internal.Ingress)},
			privateListener:  {direct},
		},
	})
	api.UseMiddleware(attachRequestContext(logger))
	return api
}

func securitySchemes() map[string]*huma.SecurityScheme {
	return map[string]*huma.SecurityScheme{
		"authWebToken": {Type: "apiKey", Name: WebTokenHeader, In: "header"},
		"webToken": {
			Type: "apiKey",
			Name: WebTokenHeader,
			In:   "header",
		},
		"healthBearer": {
			Type:   "http",
			Scheme: "bearer",
		},
		"apiBearer": {
			Type:        "http",
			Scheme:      "bearer",
			Description: "Scoped HeyBlog API key issued by a system administrator.",
		},
		"accessCookie": {
			Type: "apiKey",
			Name: "heyblog_access_token",
			In:   "cookie",
		},
		"refreshCookie": {
			Type: "apiKey",
			Name: "heyblog_refresh_token",
			In:   "cookie",
		},
	}
}

func registerOpenAPIRoutes(router *Router, mode config.Mode) {
	if mode != config.ModeDevelopment {
		return
	}
	for _, engine := range []*gin.Engine{router.Engine, router.Internal.Direct} {
		engine.GET("/openapi.json", func(ctx *gin.Context) {
			body, err := json.Marshal(router.API.OpenAPI())
			if err != nil {
				_ = ctx.Error(err)
				ctx.Abort()
				return
			}
			ctx.Data(http.StatusOK, "application/openapi+json", body)
		})
		engine.GET("/openapi.yaml", func(ctx *gin.Context) {
			body, err := router.API.OpenAPI().YAML()
			if err != nil {
				_ = ctx.Error(err)
				ctx.Abort()
				return
			}
			ctx.Data(http.StatusOK, "application/openapi+yaml", body)
		})
		swaggerUI := v5emb.New("HeyBlog API", "/openapi.json", "/swagger/")
		serveSwaggerUI := func(ctx *gin.Context) {
			ctx.Header("Content-Security-Policy", "default-src 'none'; base-uri 'none'; connect-src 'self'; font-src 'self'; form-action 'none'; frame-ancestors 'none'; img-src 'self' data:; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'")
			swaggerUI.ServeHTTP(ctx.Writer, ctx.Request)
		}
		engine.GET("/swagger", serveSwaggerUI)
		engine.GET("/swagger/*asset", serveSwaggerUI)
	}
}
