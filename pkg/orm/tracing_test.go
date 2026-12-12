package orm

import (
	"context"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

type patientModel struct {
	ID   uint   `gorm:"primaryKey"`
	PIN  string `gorm:"size:20"`
	Name string `gorm:"size:100"`
}

func TestQueryVariablesOmittedFromTraces(t *testing.T) {
	prev := otel.GetTracerProvider()
	defer otel.SetTracerProvider(prev)

	exporter := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exporter))
	defer func() {
		_ = tp.Shutdown(context.Background())
	}()
	otel.SetTracerProvider(tp)

	db := NewSQLiteOrm(&OrmConfig{})

	if err := db.AutoMigrate(&patientModel{}); err != nil {
		t.Fatalf("AutoMigrate failed: %v", err)
	}

	tracer := otel.Tracer("test-tracer")
	ctx, span := tracer.Start(context.Background(), "test-span")

	fakePIN := "199001011234"
	patient := patientModel{
		PIN:  fakePIN,
		Name: "Test Person",
	}
	if err := db.WithContext(ctx).Create(&patient).Error; err != nil {
		t.Fatalf("Create failed: %v", err)
	}

	var found patientModel
	if err := db.WithContext(ctx).Where("pin = ?", fakePIN).First(&found).Error; err != nil {
		t.Fatalf("Where query failed: %v", err)
	}

	span.End()

	spans := exporter.GetSpans()
	if len(spans) == 0 {
		t.Fatal("expected spans to be recorded, but got none")
	}

	var querySpans int
	for _, s := range spans {
		for _, attr := range s.Attributes {
			if string(attr.Key) == "db.query.text" {
				stmt := attr.Value.AsString()

				if strings.Contains(stmt, fakePIN) {
					t.Errorf("span %q contains query variable %q in db.query.text: %s", s.Name, fakePIN, stmt)
				}
				if s.Parent.SpanID() == span.SpanContext().SpanID() {
					querySpans++
					if !strings.Contains(stmt, "?") {
						t.Errorf("span %q db.query.text does not contain '?' placeholder: %s", s.Name, stmt)
					}
				}
			}
		}
	}

	if querySpans < 2 {
		t.Errorf("expected at least 2 query spans (insert and where), got %d", querySpans)
	}
}
