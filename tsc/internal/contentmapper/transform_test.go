package contentmapper_test

import (
	"errors"
	"io"
	"net"
	"testing"
	"testing/synctest"

	"github.com/microsoft/TypeScript/tsc/internal/ast"
	"github.com/microsoft/TypeScript/tsc/internal/contentmapper"
	"github.com/microsoft/TypeScript/tsc/internal/core"
	"github.com/microsoft/TypeScript/tsc/internal/ipc"
	"github.com/microsoft/TypeScript/tsc/internal/locale"
	"github.com/microsoft/TypeScript/tsc/internal/spanmap"
	"github.com/microsoft/TypeScript/tsc/internal/tspath"
	"gotest.tools/v3/assert"
)

// A dynamicConfig mapper's process starts when its project is opened to compute the transform identity,
// so an initialize failure there must still be reported as an initialize failure.
func TestTransformAndParseReportsInitializeTimeoutWhenOpeningDynamicProject(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		spawner := contentmapper.SpawnerFunc(func(command []string, dir string, stderr io.Writer) (io.ReadWriteCloser, error) {
			client, server := net.Pipe()
			go func() {
				defer server.Close()
				_, _ = ipc.NewJSONRPCProtocol(server).ReadMessage()
				<-t.Context().Done()
			}()
			return client, nil
		})
		host := contentmapper.NewHost(t.Context(), spawner, locale.Default)
		defer host.Close()
		mapper := &contentmapper.Mapper{Name: "dynamic", Version: "1.0.0", Exec: []string{"mapper"}, DynamicConfig: true}
		project := host.Project(contentmapper.ProjectSpec{
			ConfigFileName:  "/repo/tsconfig.json",
			Mappers:         []*contentmapper.Mapper{mapper},
			CompilerOptions: &core.CompilerOptions{},
		})
		defer project.Close()

		_, err := contentmapper.TransformAndParse(
			ast.SourceFileParseOptions{FileName: "/repo/a.vue", PathKey: "/repo/a.vue"},
			"",
			mapper,
			project,
		)
		transformError, ok := errors.AsType[*contentmapper.TransformError](err)
		assert.Assert(t, ok, "expected TransformError, got %v", err)
		assert.Equal(t, transformError.Kind, contentmapper.TransformErrorKindInitialize)
		initializeError, ok := errors.AsType[*contentmapper.InitializeError](err)
		assert.Assert(t, ok, "expected InitializeError, got %v", err)
		assert.Equal(t, initializeError.Kind, contentmapper.InitializeErrorKindNoResponse)
		assert.Equal(t, initializeError.TimeoutSeconds, 5)
	})
}

func TestParseResultSupplementalFileExtensions(t *testing.T) {
	t.Parallel()
	mappings := spanmap.New(nil)
	result := contentmapper.Result{
		VirtualExtension: ".ts",
		Mappings:         mappings,
		Supplemental: []contentmapper.MappedResult{
			{VirtualExtension: ".js", Mappings: mappings},
			{VirtualExtension: ".jsx", Mappings: mappings},
			{VirtualExtension: ".ts", Mappings: mappings},
			{VirtualExtension: ".tsx", Mappings: mappings},
			{VirtualExtension: ".mts", Mappings: mappings},
			{VirtualExtension: ".cts", Mappings: mappings},
			{VirtualExtension: ".json", Mappings: mappings},
		},
	}
	files, err := contentmapper.ParseResult(
		ast.SourceFileParseOptions{FileName: "/component.astro", PathKey: "/component.astro"},
		"",
		&contentmapper.Mapper{Extensions: []string{".astro"}, Name: "mapper"},
		"transform-identity",
		result,
	)
	assert.NilError(t, err)
	assert.Equal(t, files.Canonical.ContentMapperTransformIdentity(), "transform-identity")
	canonicalSupplementals := files.Canonical.SupplementalSourceFiles()
	assert.Equal(t, len(canonicalSupplementals), len(files.Supplemental))

	expected := []struct {
		fileName   string
		scriptKind core.ScriptKind
	}{
		{"/component.astro.0.js", core.ScriptKindJS},
		{"/component.astro.1.jsx", core.ScriptKindJSX},
		{"/component.astro.2.ts", core.ScriptKindTS},
		{"/component.astro.3.tsx", core.ScriptKindTSX},
		{"/component.astro.4.mts", core.ScriptKindTS},
		{"/component.astro.5.cts", core.ScriptKindTS},
		{"/component.astro.6.json", core.ScriptKindJSON},
	}
	assert.Equal(t, len(files.Supplemental), len(expected))
	for i, expected := range expected {
		assert.Equal(t, files.Supplemental[i].FileName().AsString(), expected.fileName)
		assert.Equal(t, files.Supplemental[i].PathKey(), tspath.PathKeyFromCanonical(expected.fileName))
		assert.Equal(t, files.Supplemental[i].ScriptKind, expected.scriptKind)
		assert.Equal(t, files.Supplemental[i].ContentMapperTransformIdentity(), "transform-identity")
		assert.Assert(t, canonicalSupplementals[i] == files.Supplemental[i])
		assert.Assert(t, files.Supplemental[i].CanonicalSourceFile() == files.Canonical)
	}
}

func TestParseResultAllowsSupplementalModules(t *testing.T) {
	t.Parallel()
	mappings := spanmap.New(nil)
	files, err := contentmapper.ParseResult(
		ast.SourceFileParseOptions{FileName: "/component.astro", PathKey: "/component.astro"},
		"",
		&contentmapper.Mapper{Extensions: []string{".astro"}, Name: "mapper"},
		"",
		contentmapper.Result{
			Text:             "export {};",
			VirtualExtension: ".ts",
			Mappings:         mappings,
			Supplemental: []contentmapper.MappedResult{{
				Text:             "export const value = 1;",
				VirtualExtension: ".mts",
				Mappings:         mappings,
			}},
		},
	)
	assert.NilError(t, err)
	assert.Assert(t, ast.IsExternalModule(files.Supplemental[0]))
}

func TestParseResultDoesNotLeakCanonicalModuleForcingToSupplementals(t *testing.T) {
	t.Parallel()
	mappings := spanmap.New(nil)
	files, err := contentmapper.ParseResult(
		ast.SourceFileParseOptions{FileName: "/component.astro", PathKey: "/component.astro"},
		"",
		&contentmapper.Mapper{Name: "mapper"},
		"",
		contentmapper.Result{
			Text:             "const canonical = 1;",
			VirtualExtension: ".mts",
			Mappings:         mappings,
			Supplemental: []contentmapper.MappedResult{{
				Text:             "const supplemental = 1;",
				VirtualExtension: ".ts",
				Mappings:         mappings,
			}},
		},
	)
	assert.NilError(t, err)
	assert.Assert(t, files.Canonical.ParseOptions().ExternalModuleIndicatorOptions.Force)
	assert.Assert(t, !files.Supplemental[0].ParseOptions().ExternalModuleIndicatorOptions.Force)
}
