package im

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/Tencent/WeKnora/internal/types"
	"github.com/hibiken/asynq"
)

type fakeTemporaryDocuments struct {
	createFn      func(context.Context, uint64, string, string, string, int64, io.Reader, types.TemporaryDocumentCreateOptions) (*types.TemporaryDocument, error)
	getFn         func(context.Context, uint64, string, string) (*types.TemporaryDocument, error)
	describeFn    func(context.Context, uint64, string, []string) (*types.TemporaryDocumentPromptResult, error)
	resolveFn     func(context.Context, uint64, string, []string, string) (*types.TemporaryDocumentPromptResult, error)
	createCalls   int
	describeCalls int
	resolveCalls  int
}

func (f *fakeTemporaryDocuments) Create(
	ctx context.Context, tenantID uint64, sessionID, fileName, mimeType string,
	fileSize int64, reader io.Reader, options types.TemporaryDocumentCreateOptions,
) (*types.TemporaryDocument, error) {
	f.createCalls++
	return f.createFn(ctx, tenantID, sessionID, fileName, mimeType, fileSize, reader, options)
}

func (f *fakeTemporaryDocuments) Get(
	ctx context.Context, tenantID uint64, sessionID, documentID string,
) (*types.TemporaryDocument, error) {
	if f.getFn == nil {
		return nil, errors.New("not configured")
	}
	return f.getFn(ctx, tenantID, sessionID, documentID)
}

func (f *fakeTemporaryDocuments) OpenFile(
	context.Context, uint64, string, string,
) (io.ReadCloser, string, error) {
	return nil, "", errors.New("not implemented")
}

func (f *fakeTemporaryDocuments) List(context.Context, uint64, string) ([]*types.TemporaryDocument, error) {
	return nil, nil
}

func (f *fakeTemporaryDocuments) Delete(context.Context, uint64, string, string) error {
	return nil
}

func (f *fakeTemporaryDocuments) ResolveForPrompt(
	ctx context.Context, tenantID uint64, sessionID string, documentIDs []string, query string,
) (*types.TemporaryDocumentPromptResult, error) {
	f.resolveCalls++
	return f.resolveFn(ctx, tenantID, sessionID, documentIDs, query)
}

func (f *fakeTemporaryDocuments) DescribeForAgent(
	ctx context.Context, tenantID uint64, sessionID string, documentIDs []string,
) (*types.TemporaryDocumentPromptResult, error) {
	f.describeCalls++
	return f.describeFn(ctx, tenantID, sessionID, documentIDs)
}

func (f *fakeTemporaryDocuments) Process(context.Context, *asynq.Task) error {
	return nil
}

func (f *fakeTemporaryDocuments) CleanupExpired(context.Context) error {
	return nil
}

func attachmentTestService(documents *fakeTemporaryDocuments) *Service {
	return &Service{temporaryDocuments: documents}
}

func agentModeAttachment() *types.CustomAgent {
	return &types.CustomAgent{Config: types.CustomAgentConfig{AgentMode: types.AgentModeSmartReasoning}}
}

func newAttachmentTestSession() *types.Session {
	return &types.Session{ID: "sess-1", TenantID: 7}
}

func TestPrepareIMAttachmentsAgentStoresTemporaryDocumentAndUsesManifest(t *testing.T) {
	content := []byte("sheet,amount\nA,10\n")
	var storedBytes int64
	documents := &fakeTemporaryDocuments{
		createFn: func(
			_ context.Context, tenantID uint64, sessionID, fileName, _ string,
			fileSize int64, reader io.Reader, _ types.TemporaryDocumentCreateOptions,
		) (*types.TemporaryDocument, error) {
			if tenantID != 7 || sessionID != "sess-1" {
				t.Fatalf("Create scope = tenant %d session %q", tenantID, sessionID)
			}
			data, err := io.ReadAll(reader)
			if err != nil {
				t.Fatalf("read stored bytes: %v", err)
			}
			storedBytes = int64(len(data))
			return &types.TemporaryDocument{
				ID: "doc-1", ResourceRef: "provider://bucket/doc-1", FileName: fileName, FileSize: fileSize,
			}, nil
		},
		describeFn: func(
			_ context.Context, tenantID uint64, sessionID string, documentIDs []string,
		) (*types.TemporaryDocumentPromptResult, error) {
			if tenantID != 7 || sessionID != "sess-1" || len(documentIDs) != 1 || documentIDs[0] != "doc-1" {
				t.Fatalf("DescribeForAgent = tenant %d session %q ids %v", tenantID, sessionID, documentIDs)
			}
			return &types.TemporaryDocumentPromptResult{Attachments: types.MessageAttachments{{
				ID:          "doc-1",
				URL:         "provider://bucket/doc-1",
				FileName:    "orders.csv",
				FileType:    ".csv",
				FileSize:    int64(len(content)),
				Status:      types.TemporaryDocumentStatusReady,
				ContentMode: types.AttachmentContentModeOnDemand,
				Outline:     "## Sheet1",
			}}}, nil
		},
	}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              content,
		fileName:             "orders.csv",
	}

	attachments, _, _, err := attachmentTestService(documents).prepareIMAttachments(
		context.Background(), newAttachmentTestSession(), agentModeAttachment(),
		&IncomingMessage{MessageType: MessageTypeFile, FileName: "orders.csv"}, adapter,
	)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	if len(attachments) != 1 {
		t.Fatalf("attachment count = %d, want 1", len(attachments))
	}
	attachment := attachments[0]
	if attachment.ID != "doc-1" {
		t.Errorf("attachment ID = %q, want doc-1", attachment.ID)
	}
	if attachment.ContentMode != types.AttachmentContentModeOnDemand {
		t.Errorf("content mode = %q, want %q", attachment.ContentMode, types.AttachmentContentModeOnDemand)
	}
	if attachment.Content != "" {
		t.Errorf("agent attachment should not carry the truncated inline preview, got %q", attachment.Content)
	}
	if storedBytes != int64(len(content)) {
		t.Errorf("stored bytes = %d, want %d", storedBytes, len(content))
	}
	if documents.createCalls != 1 || documents.describeCalls != 1 {
		t.Errorf("create/describe calls = %d/%d, want 1/1", documents.createCalls, documents.describeCalls)
	}
	if documents.resolveCalls != 0 {
		t.Errorf("ResolveForPrompt calls = %d, want 0 in agent mode", documents.resolveCalls)
	}
}

func TestPrepareIMAttachmentsQuickAnswerResolvesParsedContent(t *testing.T) {
	content := []byte("name,amount\nAlice,10\n")
	documents := &fakeTemporaryDocuments{
		createFn: func(
			_ context.Context, _ uint64, _, fileName, _ string,
			fileSize int64, _ io.Reader, _ types.TemporaryDocumentCreateOptions,
		) (*types.TemporaryDocument, error) {
			return &types.TemporaryDocument{
				ID: "doc-2", ResourceRef: "provider://bucket/doc-2", FileName: fileName, FileSize: fileSize,
			}, nil
		},
		getFn: func(
			_ context.Context, _ uint64, _ string, documentID string,
		) (*types.TemporaryDocument, error) {
			return &types.TemporaryDocument{ID: documentID, Status: types.TemporaryDocumentStatusReady}, nil
		},
		resolveFn: func(
			_ context.Context, _ uint64, _ string, documentIDs []string, _ string,
		) (*types.TemporaryDocumentPromptResult, error) {
			if len(documentIDs) != 1 || documentIDs[0] != "doc-2" {
				t.Fatalf("ResolveForPrompt ids = %v", documentIDs)
			}
			return &types.TemporaryDocumentPromptResult{Attachments: types.MessageAttachments{{
				ID:          "doc-2",
				URL:         "provider://bucket/doc-2",
				FileName:    "orders.csv",
				FileType:    ".csv",
				FileSize:    int64(len(content)),
				Content:     "name,amount\nAlice,10",
				ContentMode: types.AttachmentContentModeFull,
				TokenCount:  12,
			}}}, nil
		},
	}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              content,
		fileName:             "orders.csv",
	}

	attachments, _, _, err := attachmentTestService(documents).prepareIMAttachments(
		context.Background(), newAttachmentTestSession(), nil,
		&IncomingMessage{MessageType: MessageTypeFile, FileName: "orders.csv"}, adapter,
	)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	attachment := attachments[0]
	if attachment.ID != "doc-2" {
		t.Errorf("attachment ID = %q, want doc-2", attachment.ID)
	}
	if attachment.Content != "name,amount\nAlice,10" {
		t.Errorf("content = %q, want resolved document content", attachment.Content)
	}
	if attachment.ContentMode != types.AttachmentContentModeFull {
		t.Errorf("content mode = %q, want full", attachment.ContentMode)
	}
	if documents.resolveCalls != 1 {
		t.Errorf("ResolveForPrompt calls = %d, want 1", documents.resolveCalls)
	}
	if documents.describeCalls != 0 {
		t.Errorf("DescribeForAgent calls = %d, want 0 for quick answer", documents.describeCalls)
	}
}

func TestPrepareIMAttachmentsFallsBackWhenDocumentStoreFails(t *testing.T) {
	content := []byte("line one\nline two\n")
	documents := &fakeTemporaryDocuments{
		createFn: func(
			context.Context, uint64, string, string, string, int64, io.Reader, types.TemporaryDocumentCreateOptions,
		) (*types.TemporaryDocument, error) {
			return nil, errors.New("storage unavailable")
		},
	}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              content,
		fileName:             "notes.txt",
	}

	attachments, _, _, err := attachmentTestService(documents).prepareIMAttachments(
		context.Background(), newAttachmentTestSession(), nil,
		&IncomingMessage{MessageType: MessageTypeFile, FileName: "notes.txt"}, adapter,
	)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	attachment := attachments[0]
	if attachment.ID != "" {
		t.Errorf("attachment ID = %q, want empty after store failure", attachment.ID)
	}
	if !strings.Contains(attachment.Content, "line one") {
		t.Errorf("fallback content = %q, want inline preview", attachment.Content)
	}
	if documents.describeCalls != 0 || documents.resolveCalls != 0 {
		t.Errorf("describe/resolve calls = %d/%d, want 0/0", documents.describeCalls, documents.resolveCalls)
	}
}

func TestPrepareIMAttachmentsAgentFallsBackWhenManifestFails(t *testing.T) {
	content := []byte("alpha\nbeta\n")
	documents := &fakeTemporaryDocuments{
		createFn: func(
			_ context.Context, _ uint64, _, fileName, _ string,
			fileSize int64, _ io.Reader, _ types.TemporaryDocumentCreateOptions,
		) (*types.TemporaryDocument, error) {
			return &types.TemporaryDocument{ID: "doc-3", FileName: fileName, FileSize: fileSize}, nil
		},
		describeFn: func(
			context.Context, uint64, string, []string,
		) (*types.TemporaryDocumentPromptResult, error) {
			return nil, errors.New("manifest unavailable")
		},
	}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              content,
		fileName:             "notes.txt",
	}

	attachments, _, _, err := attachmentTestService(documents).prepareIMAttachments(
		context.Background(), newAttachmentTestSession(), agentModeAttachment(),
		&IncomingMessage{MessageType: MessageTypeFile, FileName: "notes.txt"}, adapter,
	)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	attachment := attachments[0]
	if attachment.ID != "doc-3" {
		t.Errorf("attachment ID = %q, want doc-3", attachment.ID)
	}
	if !strings.Contains(attachment.Content, "alpha") {
		t.Errorf("fallback content = %q, want inline preview", attachment.Content)
	}
	if attachment.ContentMode != types.AttachmentContentModeFull {
		t.Errorf("content mode = %q, want full so a complete fallback is inlined", attachment.ContentMode)
	}
	if documents.resolveCalls != 0 {
		t.Errorf("ResolveForPrompt calls = %d, want 0 in agent mode", documents.resolveCalls)
	}
}

func TestPrepareIMAttachmentsAgentKeepsTruncatedFallbackOnDemand(t *testing.T) {
	content := []byte(strings.Repeat("x", maxIMAttachmentContentBytes+1))
	documents := &fakeTemporaryDocuments{
		createFn: func(
			_ context.Context, _ uint64, _, fileName, _ string,
			fileSize int64, _ io.Reader, _ types.TemporaryDocumentCreateOptions,
		) (*types.TemporaryDocument, error) {
			return &types.TemporaryDocument{ID: "doc-4", FileName: fileName, FileSize: fileSize}, nil
		},
		describeFn: func(
			context.Context, uint64, string, []string,
		) (*types.TemporaryDocumentPromptResult, error) {
			return nil, errors.New("manifest unavailable")
		},
	}
	adapter := &attachmentTestAdapter{
		lifecycleTestAdapter: &lifecycleTestAdapter{},
		content:              content,
		fileName:             "dump.txt",
	}

	attachments, _, _, err := attachmentTestService(documents).prepareIMAttachments(
		context.Background(), newAttachmentTestSession(), agentModeAttachment(),
		&IncomingMessage{MessageType: MessageTypeFile, FileName: "dump.txt"}, adapter,
	)
	if err != nil {
		t.Fatalf("prepareIMAttachments() error = %v", err)
	}
	attachment := attachments[0]
	if !attachment.IsTruncated {
		t.Fatal("expected the fallback preview to be truncated")
	}
	if attachment.ContentMode == types.AttachmentContentModeFull {
		t.Error("truncated fallback must not be marked full")
	}
	if attachment.ID != "doc-4" {
		t.Errorf("attachment ID = %q, want doc-4 so read_file can page the original", attachment.ID)
	}
}
