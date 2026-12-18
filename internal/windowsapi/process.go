package windowsapi

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"runinbg/internal/model"
)

const (
	createSuspended        = 0x00000004
	createNewProcessGroup  = 0x00000200
	createUnicodeEnv       = 0x00000400
	createNoWindow         = 0x08000000
	createBreakawayFromJob = 0x01000000
	extendedStartupInfo    = 0x00080000

	procThreadAttributeHandleList = 0x00020002

	extendedLimitInformation  = 9
	jobObjectLimitKillOnClose = 0x00002000
	jobObjectAllAccess        = 0x001f001f
)

const (
	errorAccessDenied = syscall.Errno(5)
)

var (
	kernel32                 = syscall.NewLazyDLL("kernel32.dll")
	procCreateJobObjectW     = kernel32.NewProc("CreateJobObjectW")
	procAssignProcessToJob   = kernel32.NewProc("AssignProcessToJobObject")
	procSetInformationJob    = kernel32.NewProc("SetInformationJobObject")
	procTerminateJobObject   = kernel32.NewProc("TerminateJobObject")
	procGetExitCodeProcess   = kernel32.NewProc("GetExitCodeProcess")
	procQueryFullProcessPath = kernel32.NewProc("QueryFullProcessImageNameW")
	procOpenProcess          = kernel32.NewProc("OpenProcess")
	procResumeThread         = kernel32.NewProc("ResumeThread")
	procIsProcessInJob       = kernel32.NewProc("IsProcessInJob")
	procInitializeAttributes = kernel32.NewProc("InitializeProcThreadAttributeList")
	procUpdateAttribute      = kernel32.NewProc("UpdateProcThreadAttribute")
	procDeleteAttributes     = kernel32.NewProc("DeleteProcThreadAttributeList")
)

type startupInfoEx struct {
	syscall.StartupInfo
	attributes unsafe.Pointer
}

type basicLimitInformation struct {
	PerProcessUserTimeLimit int64
	PerJobUserTimeLimit     int64
	LimitFlags              uint32
	_                       uint32
	MinimumWorkingSetSize   uintptr
	MaximumWorkingSetSize   uintptr
	ActiveProcessLimit      uint32
	_                       uint32
	Affinity                uintptr
	PriorityClass           uint32
	SchedulingClass         uint32
}

type ioCounters struct {
	ReadOperationCount  uint64
	WriteOperationCount uint64
	OtherOperationCount uint64
	ReadTransferCount   uint64
	WriteTransferCount  uint64
	OtherTransferCount  uint64
}

type extendedLimitInfo struct {
	BasicLimitInformation basicLimitInformation
	IoInfo                ioCounters
	ProcessMemoryLimit    uintptr
	JobMemoryLimit        uintptr
	PeakProcessMemoryUsed uintptr
	PeakJobMemoryUsed     uintptr
}

type Job struct {
	handle syscall.Handle
}

type Process struct {
	PID        uint32
	Handle     syscall.Handle
	Thread     syscall.Handle
	CreationAt uint64
}

type StartOptions struct {
	Program string
	Args    []string
	Dir     string
	Env     map[string]string
	StdIn   *os.File
	StdOut  *os.File
	StdErr  *os.File
}

func NewJob(name string, killOnClose bool) (*Job, error) {
	namePtr, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	r1, _, callErr := procCreateJobObjectW.Call(0, uintptr(unsafe.Pointer(namePtr)))
	if r1 == 0 {
		return nil, callErr
	}
	job := &Job{handle: syscall.Handle(r1)}
	if killOnClose {
		info := extendedLimitInfo{}
		info.BasicLimitInformation.LimitFlags = jobObjectLimitKillOnClose
		r1, _, callErr = procSetInformationJob.Call(
			uintptr(job.handle),
			extendedLimitInformation,
			uintptr(unsafe.Pointer(&info)),
			unsafe.Sizeof(info),
		)
		if r1 == 0 {
			_ = job.Close()
			return nil, fmt.Errorf("configure job object: %w", callErr)
		}
	}
	return job, nil
}

func (j *Job) Close() error {
	if j == nil || j.handle == 0 {
		return nil
	}
	err := syscall.CloseHandle(j.handle)
	j.handle = 0
	return err
}

func (j *Job) Assign(p *Process) error {
	if j == nil || j.handle == 0 {
		return errors.New("job object is closed")
	}
	r1, _, callErr := procAssignProcessToJob.Call(uintptr(j.handle), uintptr(p.Handle))
	if r1 == 0 {
		return fmt.Errorf("assign process %d to job: %w", p.PID, callErr)
	}
	return nil
}

func (j *Job) Terminate(exitCode uint32) error {
	if j == nil || j.handle == 0 {
		return nil
	}
	r1, _, callErr := procTerminateJobObject.Call(uintptr(j.handle), uintptr(exitCode))
	if r1 == 0 {
		return fmt.Errorf("terminate job: %w", callErr)
	}
	return nil
}

func StartDetached(options StartOptions, suspended bool) (*Process, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	app, err := syscall.UTF16PtrFromString(options.Program)
	if err != nil {
		return nil, fmt.Errorf("program path: %w", err)
	}
	commandLine := BuildCommandLine(options.Program, options.Args)
	command, err := syscall.UTF16PtrFromString(commandLine)
	if err != nil {
		return nil, fmt.Errorf("command line: %w", err)
	}
	var dir *uint16
	if options.Dir != "" {
		dir, err = syscall.UTF16PtrFromString(options.Dir)
		if err != nil {
			return nil, fmt.Errorf("working directory: %w", err)
		}
	}
	env, err := buildEnvironmentBlock(options.Env)
	if err != nil {
		return nil, err
	}

	var handles []*os.File
	stdIn, err := prepareHandle(options.StdIn, os.O_RDONLY)
	if err != nil {
		return nil, fmt.Errorf("stdin: %w", err)
	}
	handles = append(handles, stdIn)
	stdOut, err := prepareHandle(options.StdOut, os.O_WRONLY)
	if err != nil {
		closeFiles(handles)
		return nil, fmt.Errorf("stdout: %w", err)
	}
	handles = append(handles, stdOut)
	stdErr, err := prepareHandle(options.StdErr, os.O_WRONLY)
	if err != nil {
		closeFiles(handles)
		return nil, fmt.Errorf("stderr: %w", err)
	}
	handles = append(handles, stdErr)
	defer closeFiles(handles)

	stdHandles := []syscall.Handle{syscall.Handle(stdIn.Fd()), syscall.Handle(stdOut.Fd()), syscall.Handle(stdErr.Fd())}
	inherited := make([]syscall.Handle, 0, len(stdHandles))
	for _, handle := range stdHandles {
		found := false
		for _, existing := range inherited {
			if handle == existing {
				found = true
				break
			}
		}
		if !found {
			inherited = append(inherited, handle)
		}
	}
	var attributeSize uintptr
	_, _, sizeErr := procInitializeAttributes.Call(0, 1, 0, uintptr(unsafe.Pointer(&attributeSize)))
	if attributeSize == 0 || !errors.Is(sizeErr, syscall.ERROR_INSUFFICIENT_BUFFER) {
		return nil, fmt.Errorf("query process attribute list size: %w", sizeErr)
	}
	attributeBytes := make([]byte, attributeSize)
	attributeList := unsafe.Pointer(&attributeBytes[0])
	r1, _, callErr := procInitializeAttributes.Call(uintptr(attributeList), 1, 0, uintptr(unsafe.Pointer(&attributeSize)))
	if r1 == 0 {
		return nil, fmt.Errorf("initialize process attribute list: %w", callErr)
	}
	defer func() {
		procDeleteAttributes.Call(uintptr(attributeList))
		runtime.KeepAlive(attributeBytes)
		runtime.KeepAlive(inherited)
	}()
	r1, _, callErr = procUpdateAttribute.Call(
		uintptr(attributeList), 0, procThreadAttributeHandleList,
		uintptr(unsafe.Pointer(&inherited[0])), uintptr(len(inherited))*unsafe.Sizeof(inherited[0]), 0, 0,
	)
	if r1 == 0 {
		return nil, fmt.Errorf("restrict inherited handles: %w", callErr)
	}
	startup := &startupInfoEx{
		StartupInfo: syscall.StartupInfo{
			Cb:         uint32(unsafe.Sizeof(startupInfoEx{})),
			Flags:      syscall.STARTF_USESTDHANDLES | syscall.STARTF_USESHOWWINDOW,
			ShowWindow: 0,
			StdInput:   stdHandles[0],
			StdOutput:  stdHandles[1],
			StdErr:     stdHandles[2],
		},
		attributes: attributeList,
	}
	security := &syscall.SecurityAttributes{Length: uint32(unsafe.Sizeof(syscall.SecurityAttributes{}))}
	processInfo := &syscall.ProcessInformation{}
	// DETACHED_PROCESS would override CREATE_NO_WINDOW, leaving descendants to allocate a visible console.
	flags := uint32(createNewProcessGroup | createUnicodeEnv | createNoWindow | extendedStartupInfo)
	if suspended {
		flags |= createSuspended
	}

	err = syscall.CreateProcess(app, command, security, security, true, flags|createBreakawayFromJob, env, dir, &startup.StartupInfo, processInfo)
	if err != nil {
		if errors.Is(err, errorAccessDenied) && CurrentProcessIsInJob() {
			return nil, fmt.Errorf("CreateProcess %q: parent Job does not permit breakaway; refusing to start a process whose lifetime cannot be detached: %w", options.Program, err)
		}
		return nil, fmt.Errorf("CreateProcess %q: %w", options.Program, err)
	}

	process := &Process{
		PID:    processInfo.ProcessId,
		Handle: processInfo.Process,
		Thread: processInfo.Thread,
	}
	process.CreationAt, err = processCreationTime(process.Handle)
	if err != nil {
		_ = process.Terminate(1)
		_ = process.Close()
		return nil, err
	}
	return process, nil
}

func CurrentProcessIsInJob() bool {
	current, err := syscall.GetCurrentProcess()
	if err != nil {
		return true
	}
	var inJob int32
	r1, _, _ := procIsProcessInJob.Call(uintptr(current), 0, uintptr(unsafe.Pointer(&inJob)))
	return r1 != 0 && inJob != 0
}

func (p *Process) Resume() error {
	r1, _, callErr := procResumeThread.Call(uintptr(p.Thread))
	if r1 == ^uintptr(0) {
		return fmt.Errorf("resume process %d: %w", p.PID, callErr)
	}
	return nil
}

func (p *Process) Wait(timeout time.Duration) (uint32, bool, error) {
	if p == nil || p.Handle == 0 {
		return 0, true, nil
	}
	millis := uint32(timeout / time.Millisecond)
	event, err := syscall.WaitForSingleObject(p.Handle, millis)
	switch event {
	case syscall.WAIT_OBJECT_0:
		code, err := ExitCode(p.Handle)
		return code, true, err
	case syscall.WAIT_TIMEOUT:
		return 0, false, nil
	default:
		return 0, false, fmt.Errorf("wait for process %d: event=%d: %w", p.PID, event, err)
	}
}

func (p *Process) Terminate(code uint32) error {
	return syscall.TerminateProcess(p.Handle, code)
}

func (p *Process) Close() error {
	var first error
	if p.Thread != 0 {
		first = syscall.CloseHandle(p.Thread)
		p.Thread = 0
	}
	if p.Handle != 0 {
		if err := syscall.CloseHandle(p.Handle); first == nil {
			first = err
		}
		p.Handle = 0
	}
	return first
}

func ExitCode(handle syscall.Handle) (uint32, error) {
	var code uint32
	r1, _, callErr := procGetExitCodeProcess.Call(uintptr(handle), uintptr(unsafe.Pointer(&code)))
	if r1 == 0 {
		return 0, callErr
	}
	return code, nil
}

func ProcessIdentityFromCurrent() (model.ProcessIdentity, error) {
	p, err := syscall.GetCurrentProcess()
	if err != nil {
		return model.ProcessIdentity{}, err
	}
	created, err := processCreationTime(syscall.Handle(p))
	if err != nil {
		return model.ProcessIdentity{}, err
	}
	exe, err := os.Executable()
	if err != nil {
		exe = ""
	}
	return model.ProcessIdentity{PID: uint32(os.Getpid()), CreatedAt: created, Executable: exe}, nil
}

func InspectProcess(identity model.ProcessIdentity) (alive bool, exitCode uint32, err error) {
	if identity.PID == 0 {
		return false, 0, nil
	}
	access := uint32(syscall.PROCESS_QUERY_INFORMATION | syscall.SYNCHRONIZE)
	r1, _, callErr := procOpenProcess.Call(uintptr(access), 0, uintptr(identity.PID))
	if r1 == 0 {
		if errors.Is(callErr, syscall.Errno(87)) {
			return false, 0, nil
		}
		if errors.Is(callErr, syscall.ERROR_ACCESS_DENIED) {
			return true, 0, nil
		}
		return false, 0, callErr
	}
	handle := syscall.Handle(r1)
	defer syscall.CloseHandle(handle)
	created, err := processCreationTime(handle)
	if err != nil {
		return true, 0, err
	}
	if identity.CreatedAt != 0 && created != identity.CreatedAt {
		return false, 0, nil
	}
	event, err := syscall.WaitForSingleObject(handle, 0)
	if err != nil && err != syscall.Errno(0) {
		return true, 0, err
	}
	if event == syscall.WAIT_TIMEOUT {
		return true, 0, nil
	}
	if event != syscall.WAIT_OBJECT_0 {
		return true, 0, fmt.Errorf("inspect process %d: wait event %d", identity.PID, event)
	}
	code, err := ExitCode(handle)
	return false, code, err
}

func processCreationTime(handle syscall.Handle) (uint64, error) {
	var created, exited, kernelTime, userTime syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &created, &exited, &kernelTime, &userTime); err != nil {
		return 0, fmt.Errorf("query process time: %w", err)
	}
	return uint64(created.HighDateTime)<<32 | uint64(created.LowDateTime), nil
}

func BuildCommandLine(program string, args []string) string {
	all := make([]string, 0, len(args)+1)
	all = append(all, program)
	all = append(all, args...)
	quoted := make([]string, 0, len(all))
	for _, arg := range all {
		quoted = append(quoted, quoteWindowsArg(arg))
	}
	return strings.Join(quoted, " ")
}

func quoteWindowsArg(arg string) string {
	if arg != "" && !strings.ContainsAny(arg, " \t\n\v\"") {
		return arg
	}
	var b strings.Builder
	b.WriteByte('"')
	backslashes := 0
	for _, r := range arg {
		switch r {
		case '\\':
			backslashes++
		case '"':
			for range backslashes*2 + 1 {
				b.WriteByte('\\')
			}
			b.WriteByte('"')
			backslashes = 0
		default:
			for range backslashes {
				b.WriteByte('\\')
			}
			b.WriteRune(r)
			backslashes = 0
		}
	}
	for range backslashes * 2 {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

func buildEnvironmentBlock(overrides map[string]string) (*uint16, error) {
	env := make(map[string]string)
	for _, entry := range os.Environ() {
		key, value, ok := strings.Cut(entry, "=")
		if ok && key != "" {
			deleteCaseInsensitive(env, key)
			env[key] = value
		}
	}
	for key, value := range overrides {
		if strings.ContainsRune(key, '=') || strings.ContainsRune(key, 0) {
			return nil, fmt.Errorf("invalid environment variable name %q", key)
		}
		deleteCaseInsensitive(env, key)
		env[key] = value
	}
	keys := make([]string, 0, len(env))
	for key := range env {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var block []uint16
	for _, key := range keys {
		value := key + "=" + env[key]
		encoded, err := syscall.UTF16FromString(value)
		if err != nil {
			return nil, err
		}
		block = append(block, encoded...)
	}
	block = append(block, 0)
	return &block[0], nil
}

func deleteCaseInsensitive(values map[string]string, target string) {
	for key := range values {
		if strings.EqualFold(key, target) {
			delete(values, key)
		}
	}
}

func prepareHandle(provided *os.File, nullFlags int) (*os.File, error) {
	f := provided
	if f == nil {
		var err error
		f, err = os.OpenFile("NUL", nullFlags, 0)
		if err != nil {
			return nil, err
		}
	}
	err := syscall.SetHandleInformation(syscall.Handle(f.Fd()), syscall.HANDLE_FLAG_INHERIT, syscall.HANDLE_FLAG_INHERIT)
	if err != nil {
		return nil, err
	}
	return f, nil
}

func closeFiles(files []*os.File) {
	seen := make(map[uintptr]struct{}, len(files))
	for _, f := range files {
		if f == nil {
			continue
		}
		fd := f.Fd()
		if _, ok := seen[fd]; ok {
			continue
		}
		seen[fd] = struct{}{}
		_ = f.Close()
	}
}

var _ = time.Second
