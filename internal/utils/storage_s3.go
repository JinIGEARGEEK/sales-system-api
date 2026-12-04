package utils

import (
	"context"
	"io"
	"mime/multipart"
	"path/filepath"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
)

// S3Storage stores objects in an S3-compatible bucket (AWS S3, Cloudflare
// R2, Backblaze B2, MinIO) — see biz_spec/s3-migration-plan.md. Selected via
// STORAGE_BACKEND=s3; cmd/api newStorageBackend refuses to boot unless the
// required S3_* vars are set.
type S3Storage struct {
	client *s3.Client
	bucket string
	// Timeouts per call, so a stalled S3 fails the request with an error
	// instead of hanging it until the server's own timeout. A download's
	// timeout covers streaming the whole body.
	SaveTimeout     time.Duration
	DownloadTimeout time.Duration
	DeleteTimeout   time.Duration
}

// Default S3Storage timeouts: an upload is at most MaxUploadSize; a
// download matches the server's WriteTimeout (server.WriteTimeout).
const (
	DefaultS3SaveTimeout     = time.Minute
	DefaultS3DownloadTimeout = 2 * time.Minute
	DefaultS3DeleteTimeout   = 15 * time.Second
)

// NewS3Storage builds an S3-compatible client. endpoint/forcePathStyle are
// only needed for non-AWS providers (R2/B2/MinIO) — leave endpoint empty and
// forcePathStyle false for real AWS S3.
func NewS3Storage(ctx context.Context, bucket, region, endpoint, accessKeyID, secretAccessKey string, forcePathStyle bool) (*S3Storage, error) {
	cfg, err := config.LoadDefaultConfig(ctx,
		config.WithRegion(region),
		config.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(accessKeyID, secretAccessKey, "")),
	)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if endpoint != "" {
			o.BaseEndpoint = aws.String(endpoint)
		}
		o.UsePathStyle = forcePathStyle
	})
	return &S3Storage{
		client: client, bucket: bucket,
		SaveTimeout: DefaultS3SaveTimeout, DownloadTimeout: DefaultS3DownloadTimeout, DeleteTimeout: DefaultS3DeleteTimeout,
	}, nil
}

func (s *S3Storage) Save(fh *multipart.FileHeader) (string, int64, error) {
	return saveUpload(s, fh)
}

func (s *S3Storage) Open(key string) (io.ReadCloser, error) {
	ctx, cancel := withTimeout(s.DownloadTimeout)
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		cancel()
		return nil, err
	}
	// The timeout keeps running while the body streams; closing the body
	// (fasthttp does, once sent) releases it.
	return &cancelOnClose{ReadCloser: out.Body, cancel: cancel}, nil
}

// PutKey writes r (size bytes) under key, recording its content type so
// the object says what it is in the bucket too.
func (s *S3Storage) PutKey(key string, r io.Reader, size int64) error {
	if !validKey(key) {
		return errInvalidKey(key)
	}
	ctx, cancel := withTimeout(s.SaveTimeout)
	defer cancel()
	_, err := s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(s.bucket),
		Key:           aws.String(key),
		Body:          r,
		ContentLength: aws.Int64(size),
		ContentType:   aws.String(UploadContentType(filepath.Ext(key))),
	})
	return err
}

// cancelOnClose releases a context when the stream it reads is closed.
type cancelOnClose struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (c *cancelOnClose) Close() error {
	err := c.ReadCloser.Close()
	c.cancel()
	return err
}

// withTimeout is context.WithTimeout, or no deadline for d <= 0.
func withTimeout(d time.Duration) (context.Context, context.CancelFunc) {
	if d <= 0 {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), d)
}

func (s *S3Storage) Delete(key string) error {
	if !validKey(key) {
		return errInvalidKey(key)
	}
	ctx, cancel := withTimeout(s.DeleteTimeout)
	defer cancel()
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	return err
}

func (s *S3Storage) List(ctx context.Context, fn func(StoredObject) error) error {
	pages := s3.NewListObjectsV2Paginator(s.client, &s3.ListObjectsV2Input{Bucket: aws.String(s.bucket)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return err
		}
		for _, o := range page.Contents {
			obj := StoredObject{Key: aws.ToString(o.Key), Size: aws.ToInt64(o.Size)}
			if o.LastModified != nil {
				obj.LastModified = *o.LastModified
			}
			if err := fn(obj); err != nil {
				return err
			}
		}
	}
	return nil
}
