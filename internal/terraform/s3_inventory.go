package terraform

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials/stscreds"
	"github.com/aws/aws-sdk-go-v2/feature/ec2/imds"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/sts"
	"github.com/tedilabs/terrafin/internal/project"
)

const S3InventoryCommand = "__inventory-s3"

type s3Request struct {
	Config      project.S3Read
	Bucket, Key string
	ListPrefix  *string
	Match       *objectTag
}

type objectTag struct {
	Namespace, ETag, VersionID, Digest string
}

type s3Result struct {
	Tag       objectTag
	Empty     bool
	Inventory Inventory
	Names     []string
}

func (r *Discovery) s3Source(ctx context.Context, t Target) (StateSource, error) {
	if err := r.setup(ctx, t.Root); err != nil {
		return StateSource{}, errStateAccess
	}
	current, err := targetFor(t.Root, r.conf, t.Workspace)
	if err != nil || current.Key != t.Key || current.Backend != "s3" {
		return StateSource{}, errStateChanged
	}
	if r.conf.S3.Unsupported {
		return StateSource{}, errors.New("S3 inventory requires supported AWS profile settings")
	}
	q := s3Request{Config: r.conf.S3, Bucket: r.conf.Bucket, Key: strings.TrimPrefix(t.Key, "s3://"+r.conf.Bucket+"/")}
	head, err := r.s3Probe(ctx, t.Root, q)
	if err != nil {
		return StateSource{}, err
	}
	if head.Empty && t.Workspace != "default" {
		return StateSource{}, errStateChanged
	}
	src := StateSource{Key: head.Tag.Namespace + "/" + t.Key, Empty: head.Empty}
	if !src.Empty {
		version, _ := json.Marshal(head.Tag)
		src.Version = string(version)
		q.Match = &head.Tag
		src.Read = func(ctx context.Context) (Inventory, error) {
			out, err := r.s3Probe(ctx, t.Root, q)
			return out.Inventory, err
		}
	}
	return src, nil
}

// The SDK reads profiles, SSO, environment and credential_process from the
// process environment. Never change the shared daemon's environment.
func (r Runner) s3Probe(ctx context.Context, root string, q s3Request) (s3Result, error) {
	if q.Config.Endpoint == "" && r.get("AWS_ENDPOINT_URL_S3") == "" {
		q.Config.Endpoint = r.get("AWS_S3_ENDPOINT")
	}
	exe, err := os.Executable()
	if err != nil {
		return s3Result{}, errStateAccess
	}
	cmd := exec.CommandContext(ctx, exe, S3InventoryCommand)
	cmd.Env = append(r.environment("", "", false), "PWD="+root)
	cmd.Dir = root
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = time.Second
	input, _ := json.Marshal(q)
	cmd.Stdin = bytes.NewReader(input)
	var out s3Result
	b, err := cmd.Output()
	if ctx.Err() != nil {
		return out, ctx.Err()
	}
	if err != nil || json.Unmarshal(b, &out) != nil || q.ListPrefix != nil && len(out.Names) == 0 {
		return s3Result{}, errStateAccess
	}
	return out, nil
}

// RunS3Inventory is the private read-only worker. Only routing information
// and an optional conditional validator arrive on stdin. Raw state never
// leaves this process.
func RunS3Inventory(input io.Reader, output io.Writer) error {
	var q s3Request
	if json.NewDecoder(io.LimitReader(input, 64<<10)).Decode(&q) != nil || q.Config.Unsupported || q.Key == "" || q.Bucket == "" {
		return errStateAccess
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	result, err := q.inspect(ctx)
	if err != nil {
		return errStateAccess
	}
	return json.NewEncoder(output).Encode(result)
}

func (q s3Request) inspect(ctx context.Context) (s3Result, error) {
	c := q.Config
	var opts []func(*config.LoadOptions) error
	if c.Region != "" {
		opts = append(opts, config.WithRegion(c.Region))
	}
	if c.Profile != "" {
		opts = append(opts, config.WithSharedConfigProfile(c.Profile))
	}
	if c.SkipMetadata {
		opts = append(opts, config.WithEC2IMDSClientEnableState(imds.ClientDisabled))
	}
	cfg, err := config.LoadDefaultConfig(ctx, opts...)
	if err != nil {
		return s3Result{}, err
	}
	if c.Role != "" {
		cfg.Credentials = aws.NewCredentialsCache(stscreds.NewAssumeRoleProvider(sts.NewFromConfig(cfg), c.Role, func(o *stscreds.AssumeRoleOptions) { o.RoleSessionName = c.Session }))
	}
	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if c.Endpoint != "" {
			o.BaseEndpoint = &c.Endpoint
		}
		o.UsePathStyle = c.PathStyle
	})
	endpoint := aws.ToString(client.Options().BaseEndpoint)
	if endpoint != "" {
		u, e := url.Parse(endpoint)
		if e != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
			u.Scheme != "https" && (u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback()) {
			return s3Result{}, errStateAccess
		}
	}
	if q.ListPrefix != nil {
		names, err := q.list(ctx, client)
		return s3Result{Names: names}, err
	}
	scope := fmt.Sprintf("%x", sha256.Sum256([]byte(cfg.Region+"\x00"+endpoint)))
	if q.Match == nil {
		h, err := client.HeadObject(ctx, &s3.HeadObjectInput{Bucket: &q.Bucket, Key: &q.Key, ChecksumMode: types.ChecksumModeEnabled})
		if err != nil {
			var status interface{ HTTPStatusCode() int }
			if errors.As(err, &status) && status.HTTPStatusCode() == 404 {
				return s3Result{Tag: objectTag{Namespace: scope}, Empty: true}, nil
			}
			return s3Result{}, err
		}
		if aws.ToString(h.ETag) == "" {
			return s3Result{}, errStateAccess
		}
		metadata, _ := json.Marshal([]any{
			h.LastModified, h.ContentLength, h.ChecksumSHA256, h.ChecksumCRC32,
			h.ChecksumCRC32C, h.ChecksumCRC64NVME, h.ChecksumSHA1, h.ChecksumMD5,
			h.ChecksumSHA512, h.ChecksumXXHASH128, h.ChecksumXXHASH3, h.ChecksumXXHASH64,
		})
		return s3Result{Tag: objectTag{scope, *h.ETag, aws.ToString(h.VersionId), fmt.Sprintf("%x", sha256.Sum256(metadata))}}, nil
	}
	if q.Match.Namespace != scope || q.Match.ETag == "" {
		return s3Result{}, errStateChanged
	}
	obj, err := client.GetObject(ctx, &s3.GetObjectInput{Bucket: &q.Bucket, Key: &q.Key, IfMatch: &q.Match.ETag, ChecksumMode: types.ChecksumModeEnabled})
	if err != nil {
		return s3Result{}, err
	}
	defer func() { _ = obj.Body.Close() }()
	if aws.ToString(obj.ETag) != q.Match.ETag || aws.ToString(obj.VersionId) != q.Match.VersionID {
		return s3Result{}, errStateChanged
	}
	idx, err := readInventory(ctx, obj.Body)
	return s3Result{Inventory: idx}, err
}

func (q s3Request) list(ctx context.Context, client *s3.Client) ([]string, error) {
	prefix := *q.ListPrefix
	if prefix != "" {
		prefix += "/"
	}
	names := []string{"default"}
	seen := map[string]bool{"default": true}
	in := &s3.ListObjectsV2Input{Bucket: &q.Bucket, Prefix: &prefix}
	for {
		page, err := client.ListObjectsV2(ctx, in)
		if err != nil {
			return nil, err
		}
		for _, obj := range page.Contents {
			rest, hasPrefix := strings.CutPrefix(aws.ToString(obj.Key), prefix)
			ws, key, ok := strings.Cut(rest, "/")
			if !hasPrefix || !ok || key != q.Key || ws == "" {
				continue
			}
			if seen[ws] || !project.ValidName(ws) {
				return nil, errStateFormat
			}
			names = append(names, ws)
			seen[ws] = true
		}
		if !aws.ToBool(page.IsTruncated) {
			break
		}
		next := aws.ToString(page.NextContinuationToken)
		if next == "" || next == aws.ToString(in.ContinuationToken) {
			return nil, errStateFormat
		}
		in.ContinuationToken = page.NextContinuationToken
	}
	slices.Sort(names[1:])
	return names, nil
}
