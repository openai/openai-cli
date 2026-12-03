"""Compare native Win32 Escape with a ConPTY input byte on isolated Explore instances."""
import argparse
import ctypes
from ctypes import wintypes
import importlib.util
import json
import os
from pathlib import Path
import queue
import re
import subprocess
import sys
import tempfile
import time

HERE = Path(__file__).resolve()
DRIVER = HERE.with_name('check_terminal.py')
spec = importlib.util.spec_from_file_location('private_terminal', DRIVER)
terminal = importlib.util.module_from_spec(spec)
spec.loader.exec_module(terminal)


def worker(pid, operation):
    w = wintypes
    lib = ctypes.WinDLL('kernel32', use_last_error=True)
    def api(name, result, *args):
        fn = getattr(lib, name)
        fn.restype = result
        fn.argtypes = args
        return fn
    def win(ok):
        if not ok:
            raise ctypes.WinError(ctypes.get_last_error())
    attach = api('AttachConsole', w.BOOL, w.DWORD)
    detach = api('FreeConsole', w.BOOL)
    clients = api('GetConsoleProcessList', w.DWORD, ctypes.POINTER(w.DWORD), w.DWORD)
    create = api('CreateFileW', w.HANDLE, w.LPCWSTR, w.DWORD, w.DWORD, ctypes.c_void_p, w.DWORD, w.DWORD, w.HANDLE)
    close = api('CloseHandle', w.BOOL, w.HANDLE)
    get_mode = api('GetConsoleMode', w.BOOL, w.HANDLE, ctypes.POINTER(w.DWORD))

    class Key(ctypes.Structure):
        _fields_ = [('down',w.BOOL),('repeat',w.WORD),('vk',w.WORD),('scan',w.WORD),
                    ('char',w.WCHAR),('ctrl',w.DWORD)]
    class Record(ctypes.Structure):
        _fields_ = [('kind',w.WORD),('key',Key)]
    assert ctypes.sizeof(Record)==20 and Record.key.offset==4
    write = api('WriteConsoleInputW', w.BOOL, w.HANDLE, ctypes.POINTER(Record), w.DWORD, ctypes.POINTER(w.DWORD))
    vk_scan = ctypes.WinDLL('user32',use_last_error=True).MapVirtualKeyW
    vk_scan.argtypes = [w.UINT,w.UINT]
    vk_scan.restype = w.UINT
    win(attach(pid))
    handle = None
    try:
        ids = (w.DWORD*12)()
        count=clients(ids,len(ids))
        if count!=2 or set(ids[:count])!={pid,os.getpid()}:
            raise RuntimeError('unexpected attached processes in private console')
        handle = create('CONIN$',0xc0000000,3,None,3,0,None)
        if handle == ctypes.c_void_p(-1).value:
            raise ctypes.WinError(ctypes.get_last_error())
        mode=w.DWORD()
        win(get_mode(handle,ctypes.byref(mode)))
        result={'private':True,'input_mode':mode.value,'line_input':bool(mode.value & 2)}
        if operation!='mode':
            vk,char={'escape':(27,'\x1b'),'letter':(67,'c')}[operation]
            records=(Record*2)()
            for index,down in enumerate((True,False)):
                records[index].kind=1
                records[index].key=Key(down,1,vk,vk_scan(vk,0),char,0)
            sent=w.DWORD()
            win(write(handle,records,2,ctypes.byref(sent)))
            if sent.value!=2:
                raise RuntimeError('partial private key event delivery')
            result['native_key_records']=sent.value
        return result
    finally:
        if handle and handle!=ctypes.c_void_p(-1).value:close(handle)
        detach()


def run_worker(pid,operation):
    child=subprocess.run([sys.executable,'-IB',str(HERE),'--worker',str(pid),operation],
                         creationflags=subprocess.DETACHED_PROCESS,capture_output=True,text=True,timeout=5)
    if child.returncode:
        raise RuntimeError((child.stderr.splitlines() or ['private input observer failed'])[-1])
    return json.loads(child.stdout)


def screen(pid):
    child=subprocess.run([sys.executable,'-IB',str(DRIVER),'--read-native-frame',str(pid)],
                         creationflags=subprocess.DETACHED_PROCESS,capture_output=True,text=True,timeout=5)
    if child.returncode:
        return {'observation_error': (child.stderr.splitlines() or ['private screen unavailable'])[-1]}
    frame=json.loads(child.stdout)
    return {'size':[frame['columns'],frame['rows']],'rows':[s.rstrip() for s in frame['text'][:9]]}


def wait_exit(s,seconds):
    until=time.monotonic()+seconds
    while time.monotonic()<until and s.terminal.poll() is None:time.sleep(.05)
    return s.terminal.poll()


def drain(s):
    while True:
        try: data=s.queue.get_nowait()
        except queue.Empty: break
        if isinstance(data,bytes):s.data.extend(data)


def selected_command_printed(output, binary):
    expected = os.path.normcase(str(binary))
    for line in terminal.ansi.sub(b'', output).decode('utf-8', 'replace').splitlines():
        match = re.fullmatch(r'''(?:&\s+)?(?:"([^"]+)"|'([^']+)'|(\S+))\s+tokenizer count''', line.strip())
        if match and os.path.normcase(next(token for token in match.groups() if token)) == expected:
            return True
    return False


def scenario(binary,home,kind,resize):
    s=terminal.Session([str(binary),'explore','--full-screen'],terminal.environment(home))
    rec={'kind':kind,'resize':resize}
    try:
        s.wait('Ctrl+G compact')
        pid=s.terminal.pid
        rec['input']=run_worker(pid,'mode')
        if kind=='native-escape':
            rec['native_letter']=run_worker(pid,'letter')
            # The observed query needs the first character from the native record.
            time.sleep(.15)
            s.key(b'ount tokens offline')
        else:
            s.key(b'count tokens offline')
        s.wait('tokenizer count')
        if resize:
            s.wait('Ctrl+G expand',s.key(b'\x07'))
            s.wait('Ctrl+G compact',s.key(b'\x07'))
            s.terminal.resize(30,8);time.sleep(.65)
            rec['small']=screen(pid)
            rec['tiny_guidance']=any('Resize to at least' in row for row in rec['small'].get('rows',[]))
            if rec['tiny_guidance']:
                s.key(b'\r')
                rec['tiny_enter_ignored']=s.terminal.poll() is None
            s.terminal.resize(120,32);time.sleep(.7)
        pre=screen(pid)
        rec['before_cancel']=pre
        rec['query_restored']=any('count tokens offline' in row for row in pre.get('rows',[]))
        if not rec['query_restored']:raise RuntimeError('missing query before cancellation')
        drain(s);start=len(s.data)
        if kind=='native-escape':
            rec['escape']=run_worker(pid,'escape')
        elif kind=='pipe-escape':s.key(b'\x1b')
        elif kind=='select':s.key(b'\r')
        else:s.key(b'\x03')
        rec['immediate_exit']=wait_exit(s,3)
        drain(s)
        delta=bytes(s.data[start:])
        rec['cancel_output']={'left_alternate_screen':b'\x1b[?1049l' in delta,'cursor_visible':b'\x1b[?25h' in delta,
                              'text':terminal.ansi.sub(b'',delta).decode('utf-8','replace')[-400:]}
        if kind == 'select':
            end = time.monotonic() + 2
            rec['selected_command'] = False
            while time.monotonic() < end:
                drain(s)
                _, left_picker, suffix = bytes(s.data[start:]).partition(b'\x1b[?1049l')
                if left_picker and selected_command_printed(suffix, binary):
                    rec['selected_command'] = True
                    break
                time.sleep(.05)
        if rec['immediate_exit'] is None:
            rec['stalled_screen']=screen(pid)
            rec['stalled_input']=run_worker(pid,'mode')
            # Explore is standalone. The fixed query can only select local help; its command never runs.
            s.key(b'\r')
            rec['after_enter_exit']=wait_exit(s,1)
            if rec['after_enter_exit'] is None:
                rec['after_enter_screen']=screen(pid)
                s.key(b'\x03');rec['after_ctrl_c_exit']=wait_exit(s,2)
    except Exception as error:
        rec['error']=str(error)[-300:]
    finally:
        rec['required_teardown']=s.terminal.poll() is None
        s.terminal.close()
    return rec


def main():
    if len(sys.argv)==4 and sys.argv[1]=='--worker':
        print(json.dumps(worker(int(sys.argv[2]),sys.argv[3])));return 0
    parser=argparse.ArgumentParser()
    parser.add_argument('--binary',required=True,type=Path)
    parser.add_argument('--output',required=True,type=Path)
    parser.add_argument('--expect-resize',choices=('yes','no'),required=True)
    a=parser.parse_args()
    if os.name!='nt':parser.error('native Windows only')
    records=[]
    for kind,resize in [('native-escape',False),('pipe-escape',False),('ctrl-c',False),('native-escape',True),('pipe-escape',True),('select',False)]:
        with tempfile.TemporaryDirectory(prefix='picker-cancel-') as d:
            r=scenario(a.binary.resolve(strict=True),Path(d),kind,resize)
        records.append(r)
        a.output.write_text(json.dumps(records,indent=2)+'\n',encoding='utf-8')
        print(kind,resize,'exit',r.get('immediate_exit'),'after-enter',r.get('after_enter_exit'),'error',r.get('error'))
    passed=all(not r.get('error') and r.get('query_restored') and
               (r.get('immediate_exit') == 0 and r.get('selected_command') if r['kind'] == 'select'
                else r.get('immediate_exit') == 130) for r in records)
    if a.expect_resize=='yes':
        passed=passed and all(r.get('tiny_guidance') and r.get('tiny_enter_ignored') for r in records if r['resize'])
    return 0 if passed else 1


if __name__=='__main__':
    sys.exit(main())
