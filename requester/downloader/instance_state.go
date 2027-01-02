package downloader

import (
	"errors"
	"github.com/golang/protobuf/proto"
	"github.com/json-iterator/go"
	"github.com/qjfoidnh/BaiduPCS-Go/pcsverbose"
	"github.com/qjfoidnh/BaiduPCS-Go/requester/transfer"
	"os"
	"sync"
)

type (
	//InstanceState 状态, 断点续传信息
	InstanceState struct {
		saveFile *os.File
		format   InstanceStateStorageFormat
		ii       transfer.DownloadInstanceInfoExporter
		mu       sync.Mutex
	}

	// InstanceStateStorageFormat 断点续传储存类型
	InstanceStateStorageFormat int
)

const (
	// InstanceStateStorageFormatJSON json 格式
	InstanceStateStorageFormatJSON = iota
	// InstanceStateStorageFormatProto3 protobuf 格式
	InstanceStateStorageFormatProto3
)

// NewInstanceState 初始化InstanceState
func NewInstanceState(saveFile *os.File, format InstanceStateStorageFormat) *InstanceState {
	return &InstanceState{
		saveFile: saveFile,
		format:   format,
	}
}

// Get keeps the original convenience API. Downloads use load to distinguish an
// empty checkpoint from a damaged one and leave unreadable progress intact.
func (is *InstanceState) Get() *transfer.DownloadInstanceInfo {
	info, err := is.load()
	if err != nil {
		pcsverbose.Verbosef("read download state: %v", err)
	}
	return info
}

func (is *InstanceState) load() (*transfer.DownloadInstanceInfo, error) {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.saveFile == nil {
		return nil, nil
	}
	stat, err := is.saveFile.Stat()
	if err != nil {
		return nil, err
	}
	if stat.Size() == 0 {
		return nil, nil
	}
	if stat.Size() > 0xffffffff || int64(int(stat.Size())) != stat.Size() {
		return nil, errors.New("download state too large")
	}
	contents := make([]byte, stat.Size())
	if _, err = is.saveFile.ReadAt(contents, 0); err != nil {
		return nil, err
	}
	state := &transfer.DownloadInstanceInfoExport{}
	if is.format == InstanceStateStorageFormatProto3 {
		err = proto.Unmarshal(contents, state)
	} else {
		err = jsoniter.Unmarshal(contents, state)
	}
	if err != nil {
		return nil, err
	}
	if state.TotalSize < 0 || len(state.Ranges) == 0 || state.GenBegin < 0 || state.GenBegin > state.TotalSize {
		return nil, errors.New("invalid download state")
	}
	for _, r := range state.Ranges {
		if r == nil || r.Begin < 0 || r.End < r.Begin || r.End > state.TotalSize {
			return nil, errors.New("invalid download range")
		}
	}
	is.ii = state
	return state.GetInstanceInfo(), nil
}

// Put 提交断点续传信息
func (is *InstanceState) Put(eii *transfer.DownloadInstanceInfo) {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.saveFile == nil {
		return
	}

	if is.ii == nil {
		is.ii = &transfer.DownloadInstanceInfoExport{}
	}
	is.ii.SetInstanceInfo(eii)
	var (
		data []byte
		err  error
	)
	switch is.format {
	case InstanceStateStorageFormatProto3:
		data, err = proto.Marshal(is.ii.(*transfer.DownloadInstanceInfoExport))
	default:
		data, err = jsoniter.Marshal(is.ii)
	}
	if err != nil {
		pcsverbose.Verbosef("encode download state: %v", err)
		return
	}

	err = is.saveFile.Truncate(int64(len(data)))
	if err != nil {
		pcsverbose.Verbosef("DEBUG: truncate file error: %s\n", err)
	}

	_, err = is.saveFile.WriteAt(data, 0)
	if err != nil {
		pcsverbose.Verbosef("DEBUG: write instance state error: %s\n", err)
	}
}

// Close 关闭
func (is *InstanceState) Close() error {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.saveFile == nil {
		return nil
	}

	err := is.saveFile.Close()
	is.saveFile = nil
	return err
}

func (der *Downloader) initInstanceState(format InstanceStateStorageFormat) (err error) {
	if der.instanceState != nil {
		return errors.New("already initInstanceState")
	}

	var saveFile *os.File
	if !der.config.IsTest && der.config.InstanceStatePath != "" {
		saveFile, err = os.OpenFile(der.config.InstanceStatePath, os.O_RDWR|os.O_CREATE, 0600)
		if err != nil {
			return err
		}
	}

	der.instanceState = NewInstanceState(saveFile, format)
	return nil
}

func (der *Downloader) removeInstanceState() error {
	der.instanceState.Close()
	if !der.config.IsTest && der.config.InstanceStatePath != "" {
		return os.Remove(der.config.InstanceStatePath)
	}
	return nil
}
