// SPDX-License-Identifier: MIT
// Copyright (c) 2026 Chris <goabonga@pm.me>

package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"

	"github.com/opentofa/opentofa/internal/logging"
)

// Bucket is the place of a state in a bucket that speaks S3.
type Bucket struct {
	Bucket string `json:"bucket"`
	// Path starts the names of the objects of the state.
	Path   string `json:"path"`
	Region string `json:"region"`
	// Endpoint is the URL of the server, empty for the one of AWS.
	Endpoint string `json:"endpoint,omitempty"`
}

func (b Bucket) String() string {
	text := "s3://" + b.Bucket + "/" + b.Path
	if b.Endpoint != "" {
		text += " at " + b.Endpoint
	}
	return text
}

var (
	// errChanged reports that an object is not the one that a write replaces.
	errChanged = errors.New("another command changed it")
	// errNoConditions reports a server on which two commands could hold the same
	// lock.
	errNoConditions = errors.New("this server does not check the conditions of a write (If-None-Match and If-Match): two commands could change the state at the same time. Nothing was changed: use another server")
)

const (
	// patience is the time that a request and its retries can take, and
	// lastPatience the one of a command that is interrupted.
	patience     = 2 * time.Minute
	lastPatience = 10 * time.Second
	attempts     = 4
)

// bucketFiles are the files of a state in a bucket. A condition protects each
// write of the state and of the lock: it only replaces what was read.
type bucketFiles struct {
	Bucket
	client *s3.Client
	// here is the directory of the state on this computer, empty to only read.
	here localFiles
	// store has the form of the files, and the key.
	store *Store
	// direct tells that a move writes: a failure leaves nothing here.
	direct bool

	// mutex protects what follows.
	mutex sync.Mutex
	// tag is the version of the state that was read or written last, empty when
	// there was none.
	tag string
	// held is the lock, nil when it is not held. unlocked tells that the command wants none.
	held     *heldLock
	unlocked bool
	// broken is why the last write failed. The contents that wait for the next
	// state, and the sums of the states that were sent, are those of unsent.go.
	broken  error
	waiting []string
	sent    []string
}

// NewBucketStore returns the store of the configuration of a directory whose
// state is in a bucket. The credentials are those of the AWS tools. No request
// is made yet.
func NewBucketStore(configuration, keyFile string, bucket Bucket) (*Store, error) {
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	// A write that is sent again finds the condition false when the first one
	// had succeeded: put looks at what is there.
	loaded, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(bucket.Region), awsconfig.WithRetryer(func() aws.Retryer {
		return retry.NewStandard(func(options *retry.StandardOptions) {
			options.MaxAttempts, options.MaxBackoff = attempts, 5*time.Second
			options.Retryables = append(options.Retryables, retry.RetryableErrorCode{Codes: map[string]struct{}{"ConditionalRequestConflict": {}}})
		})
	}))
	if err != nil {
		return nil, err
	}
	client := s3.NewFromConfig(loaded, func(options *s3.Options) {
		// Only the configuration tells where the state is, not the environment.
		options.BaseEndpoint = nil
		if bucket.Endpoint != "" {
			options.BaseEndpoint, options.UsePathStyle = aws.String(bucket.Endpoint), true
		}
		// The compatible servers do not all know the other checksums, and age
		// already detects a change of what is encrypted.
		options.RequestChecksumCalculation = aws.RequestChecksumCalculationWhenRequired
		options.ResponseChecksumValidation = aws.ResponseChecksumValidationWhenRequired
	})
	store := NewStore(configuration, keyFile)
	store.files = &bucketFiles{Bucket: bucket, client: client, here: localFiles(filepath.Join(configuration, Directory)), store: store}
	store.trusted = false
	return store, nil
}

// ReadBucket returns the store of a state in a bucket that belongs to another
// configuration, to read it only.
func ReadBucket(keyFile string, bucket Bucket) (*Store, error) {
	store, err := NewBucketStore("", keyFile, bucket)
	if err != nil {
		return nil, err
	}
	store.files.(*bucketFiles).here = ""
	return store, nil
}

func (b *bucketFiles) key(name string) *string { return aws.String(b.Path + "/" + name) }

func (b *bucketFiles) path(name string) string {
	place := b.Bucket
	place.Path += "/" + name
	return place.String()
}

func (b *bucketFiles) failure(name string, err error) error {
	return fmt.Errorf("%s: %w", b.path(name), brief(err))
}

// briefError is an error of the SDK without the details of the request.
type briefError struct {
	text string
	err  error
}

func (e *briefError) Error() string { return e.text }

func (e *briefError) Unwrap() error { return e.err }

func brief(err error) error {
	var api smithy.APIError
	var request *url.Error
	switch {
	case errors.As(err, &api):
		return &briefError{text: fmt.Sprintf("the server answers %d %s: %s", status(err), api.ErrorCode(), api.ErrorMessage()), err: err}
	case errors.As(err, &request):
		return &briefError{text: "the server cannot be reached: " + request.Err.Error(), err: err}
	}
	return err
}

// status returns the HTTP status of an error, 0 when the server gave none.
func status(err error) int {
	var response interface{ HTTPStatusCode() int }
	if errors.As(err, &response) {
		return response.HTTPStatusCode()
	}
	return 0
}

func code(err error) string {
	var api smithy.APIError
	if errors.As(err, &api) {
		return api.ErrorCode()
	}
	return ""
}

// logged logs a request once it is done. The name of a content in clear is its sum,
// which would let anyone check a guess: it is left out.
func (b *bucketFiles) logged(request, name string, start time.Time, err error) {
	if directory, _, ok := strings.Cut(name, "/"); ok {
		name = directory
	}
	// It starts with the whole name.
	if cause := errors.Unwrap(err); cause != nil {
		err = cause
	}
	logging.Debug("request to the bucket", "request", request, "place", b.path(name), logging.Failure(err), logging.Since(start))
}

// get returns an object and its version.
func (b *bucketFiles) get(name string) (content []byte, tag string, err error) {
	start := time.Now()
	defer func() { b.logged("get", name, start, err) }()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	object, err := b.client.GetObject(ctx, &s3.GetObjectInput{Bucket: &b.Bucket.Bucket, Key: b.key(name)})
	if code(err) == "NoSuchKey" {
		return nil, "", b.failure(name, fs.ErrNotExist)
	}
	if err != nil {
		return nil, "", b.failure(name, err)
	}
	content, err = io.ReadAll(object.Body)
	if err = errors.Join(err, object.Body.Close()); err != nil {
		return nil, "", b.failure(name, err)
	}
	return content, aws.ToString(object.ETag), nil
}

// version returns the version of an object, empty when there is none.
func (b *bucketFiles) version(name string) (tag string, err error) {
	start := time.Now()
	defer func() { b.logged("head", name, start, err) }()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	object, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &b.Bucket.Bucket, Key: b.key(name)})
	if status(err) == http.StatusNotFound {
		return "", nil
	}
	if err != nil {
		return "", b.failure(name, err)
	}
	return aws.ToString(object.ETag), nil
}

// condition is what must be true for a write to be done.
type condition func(*s3.PutObjectInput)

func always(*s3.PutObjectInput) {}

func ifAbsent(input *s3.PutObjectInput) { input.IfNoneMatch = aws.String("*") }

func ifVersion(tag string) condition {
	return func(input *s3.PutObjectInput) { input.IfMatch = &tag }
}

// replacing is the condition of a write that replaces a version, empty for none.
func replacing(tag string) condition {
	if tag == "" {
		return ifAbsent
	}
	return ifVersion(tag)
}

// send writes an object and returns its new version. The error is errChanged
// when the condition is false.
func (b *bucketFiles) send(ctx context.Context, name string, content []byte, only condition) (tag string, err error) {
	start := time.Now()
	defer func() { b.logged("put", name, start, err) }()
	input := &s3.PutObjectInput{Bucket: &b.Bucket.Bucket, Key: b.key(name), Body: bytes.NewReader(content)}
	only(input)
	written, err := b.client.PutObject(ctx, input)
	conditional := input.IfMatch != nil || input.IfNoneMatch != nil
	switch {
	case err == nil:
		return aws.ToString(written.ETag), nil
	case conditional && status(err) == http.StatusPreconditionFailed, input.IfMatch != nil && code(err) == "NoSuchKey":
		return "", b.failure(name, errChanged)
	case conditional && status(err) == http.StatusNotImplemented:
		return "", b.failure(name, errNoConditions)
	}
	return "", b.failure(name, err)
}

// put replaces a version of an object, empty for none, and returns the new one.
func (b *bucketFiles) put(ctx context.Context, name string, content []byte, tag string) (string, error) {
	written, err := b.send(ctx, name, content, replacing(tag))
	if !errors.Is(err, errChanged) {
		return written, err
	}
	// The answer to a first try may have been lost. What is encrypted is never
	// twice the same, nor is a lock or a state in clear, which have a random text
	// and a serial: the same content is this one.
	current, found, getErr := b.get(name)
	if getErr == nil && bytes.Equal(current, content) {
		return found, nil
	}
	return "", err
}

func (b *bucketFiles) read(name string) ([]byte, error) {
	if isState(name) {
		if left, err := b.hasUnsent(); err != nil {
			return nil, err
		} else if left {
			return nil, b.errUnsent()
		}
	} else if b.isWaiting(name) {
		return b.unsent().read(name)
	}
	if strings.HasPrefix(name, historyName+"/") && b.here != "" {
		// The one that waits here is the last one.
		if content, err := b.unsent().read(name); !errors.Is(err, fs.ErrNotExist) {
			return content, err
		}
	}
	content, tag, err := b.get(name)
	if name == stateName(b.store.inClear) && (err == nil || errors.Is(err, fs.ErrNotExist)) {
		b.mutex.Lock()
		b.tag = tag
		b.mutex.Unlock()
	}
	return content, err
}

func (b *bucketFiles) exists(name string) (bool, error) {
	if b.isWaiting(name) {
		return true, nil
	}
	tag, err := b.version(name)
	if err != nil && !isState(name) {
		// The content is written again, or waits here.
		return false, nil
	}
	return tag != "", err
}

func (b *bucketFiles) write(name string, content []byte) error {
	if isState(name) {
		return b.writeState(name, content)
	}
	return b.writeContent(name, content)
}

func (b *bucketFiles) remove(name string) (err error) {
	start := time.Now()
	defer func() { b.logged("delete", name, start, err) }()
	if isState(name) {
		// It may be the one of another command once the lock is lost.
		b.mutex.Lock()
		err := b.checkLock()
		b.mutex.Unlock()
		if err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	if _, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: &b.Bucket.Bucket, Key: b.key(name)}); err != nil {
		return b.failure(name, err)
	}
	return nil
}

// list returns the names of files to delete when nothing uses them: another command may
// use them once the lock is lost.
func (b *bucketFiles) list(directory string) ([]string, error) {
	names, err := b.names(directory)
	if err != nil {
		return nil, err
	}
	b.mutex.Lock()
	defer b.mutex.Unlock()
	return names, b.checkLock()
}

func (b *bucketFiles) names(directory string) (names []string, err error) {
	start := time.Now()
	defer func() { b.logged("list", directory, start, err) }()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	pages := s3.NewListObjectsV2Paginator(b.client, &s3.ListObjectsV2Input{Bucket: &b.Bucket.Bucket, Prefix: b.key(directory + "/")})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return nil, b.failure(directory, err)
		}
		for _, object := range page.Contents {
			names = append(names, strings.TrimPrefix(aws.ToString(object.Key), b.Path+"/"))
		}
	}
	return names, nil
}
