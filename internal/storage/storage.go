// Package storage S3への読み書きを受け持つ。
package storage

import (
	"bytes"
	"cmp"
	"context"
	"io"
	"os"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/okamyuji/bulk_file_importer_go/internal/config"
)

// Store 1つのバケット。
type Store struct {
	Client *s3.Client
	Bucket string
}

// Object 保存するときに付ける属性。空の項目は送らない。
type Object struct {
	ContentType, Disposition, MD5 string
	Metadata                      map[string]string
}

// New S3_ENDPOINTがあればその接続先に固定の資格情報でつなぎ、なければAWSの標準の手順で設定を探す。
func New(ctx context.Context, c config.Config) (*Store, error) {
	options := []func(*awsconfig.LoadOptions) error{awsconfig.WithRegion(c.S3Region)}
	if c.S3Endpoint != "" {
		options = append(options, awsconfig.WithCredentialsProvider(credentials.NewStaticCredentialsProvider(
			cmp.Or(os.Getenv("AWS_ACCESS_KEY_ID"), "test"), cmp.Or(os.Getenv("AWS_SECRET_ACCESS_KEY"), "test"), "")))
	}
	settings, err := awsconfig.LoadDefaultConfig(ctx, options...)
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(settings, func(o *s3.Options) {
		if c.S3Endpoint != "" {
			o.BaseEndpoint = &c.S3Endpoint
			o.UsePathStyle = true
		}
	})
	return &Store{Client: client, Bucket: c.S3Bucket}, nil
}

func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Put 1つのオブジェクトを保存する。
func (s *Store) Put(ctx context.Context, key string, body io.ReadSeeker, o Object) error {
	_, err := s.Client.PutObject(ctx, &s3.PutObjectInput{Bucket: &s.Bucket, Key: &key, Body: body,
		ContentType: optional(o.ContentType), ContentDisposition: optional(o.Disposition), ContentMD5: optional(o.MD5), Metadata: o.Metadata})
	return err
}

// PutBytes メモリ上の内容を保存する。
func (s *Store) PutBytes(ctx context.Context, key string, body []byte, o Object) error {
	return s.Put(ctx, key, bytes.NewReader(body), o)
}

// Get オブジェクトを読む。呼び出し側が閉じる。
func (s *Store) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := s.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: &s.Bucket, Key: &key})
	if err != nil {
		return nil, err
	}
	return out.Body, nil
}

// Compose 保存済みのオブジェクトをS3の中でつなげ、1つにする。
func (s *Store) Compose(ctx context.Context, sources []string, key string, o Object) error {
	if len(sources) == 1 {
		_, err := s.Client.CopyObject(ctx, &s3.CopyObjectInput{Bucket: &s.Bucket, Key: &key, CopySource: aws.String(s.Bucket + "/" + sources[0]),
			ContentType: optional(o.ContentType), Metadata: o.Metadata, MetadataDirective: types.MetadataDirectiveReplace})
		return err
	}
	upload, err := s.Client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{Bucket: &s.Bucket, Key: &key, ContentType: optional(o.ContentType), Metadata: o.Metadata})
	if err != nil {
		return err
	}
	if err := s.copyParts(ctx, sources, key, upload.UploadId); err != nil {
		// 未完了のアップロードは残すと課金され続けるため、停止の途中でも取り消す。
		s.Client.AbortMultipartUpload(context.WithoutCancel(ctx), &s3.AbortMultipartUploadInput{Bucket: &s.Bucket, Key: &key, UploadId: upload.UploadId})
		return err
	}
	return nil
}

func (s *Store) copyParts(ctx context.Context, sources []string, key string, uploadID *string) error {
	var parts []types.CompletedPart
	for i, source := range sources {
		number := aws.Int32(int32(i + 1))
		out, err := s.Client.UploadPartCopy(ctx, &s3.UploadPartCopyInput{Bucket: &s.Bucket, Key: &key, UploadId: uploadID, PartNumber: number, CopySource: aws.String(s.Bucket + "/" + source)})
		if err != nil {
			return err
		}
		parts = append(parts, types.CompletedPart{ETag: out.CopyPartResult.ETag, PartNumber: number})
	}
	_, err := s.Client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{Bucket: &s.Bucket, Key: &key, UploadId: uploadID, MultipartUpload: &types.CompletedMultipartUpload{Parts: parts}})
	return err
}
