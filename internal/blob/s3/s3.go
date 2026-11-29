// Copyright (C) 2024 The Syncthing Authors.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this file,
// You can obtain one at https://mozilla.org/MPL/2.0/.

package s3

import (
	"context"
	"io"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	transfertypes "github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/syncthing/syncthing/internal/blob"
)

var _ blob.Store = (*Session)(nil)

type Session struct {
	bucket   string
	client   *s3.Client
	transfer *transfermanager.Client
}

type Object = types.Object

func NewSession(endpoint, region, bucket, accessKeyID, secretKey string) (*Session, error) {
	opts := s3.Options{
		Region:       region,
		Credentials:  credentials.NewStaticCredentialsProvider(accessKeyID, secretKey, ""),
		UsePathStyle: true,
	}
	if endpoint != "" {
		opts.BaseEndpoint = aws.String(endpoint)
	}
	client := s3.New(opts)
	transfer := transfermanager.New(client, func(opts *transfermanager.Options) {
		opts.GetObjectType = transfertypes.GetObjectRanges
		// 	opts.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
	})
	return &Session{
		bucket:   bucket,
		client:   client,
		transfer: transfer,
	}, nil
}

func (s *Session) Upload(ctx context.Context, key string, r io.Reader) error {
	_, err := s.transfer.UploadObject(ctx, &transfermanager.UploadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   r,
	})
	return err
}

func (s *Session) Download(ctx context.Context, key string, w blob.Writer) error {
	_, err := s.transfer.DownloadObject(ctx, &transfermanager.DownloadObjectInput{
		Bucket:   aws.String(s.bucket),
		Key:      aws.String(key),
		WriterAt: w,
	})
	return err
}

func (s *Session) LatestKey(ctx context.Context) (string, error) {
	var latestKey string
	var lastModified time.Time
	if err := s.list(ctx, func(obj *Object) bool {
		if latestKey == "" || obj.LastModified.After(lastModified) {
			latestKey = *obj.Key
			lastModified = *obj.LastModified
		}
		return true
	}); err != nil {
		return "", err
	}
	return latestKey, nil
}

func (s *Session) list(ctx context.Context, fn func(*Object) bool) error {
	opts := &s3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
	}
	for {
		resp, err := s.client.ListObjectsV2(ctx, opts)
		if err != nil {
			return err
		}

		for _, item := range resp.Contents {
			if !fn(&item) {
				return nil
			}
		}

		if resp.NextContinuationToken == nil || *resp.NextContinuationToken == "" {
			break
		}
		opts.ContinuationToken = resp.NextContinuationToken
	}

	return nil
}
