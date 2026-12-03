"""Exercise the shipping CLI with synthetic inputs and private terminal devices."""
import argparse
import contextlib
import ctypes
import email.policy
from email.parser import BytesParser
import hashlib
import http.server
import io
import json
import os
from pathlib import Path
import platform
import re
import subprocess
import sys
import tempfile
import threading
import urllib.parse
import zipfile

SUMMARY = "Checks access by writing test files to your cloud storage. Success enables Private Safety Processing with the project's existing retention policy"
ZIP_HELP = "For a ZIP upload, pass the .zip path or use - to read the ZIP from stdin"
PAGE_ONE = "inventory_first"
PAGE_TWO = "inventory_second"
SENTINEL = "synthetic-inventory-redaction-canary"
API = "sk-synthetic-not-a-key"
ADMIN = "sk-admin-synthetic-not-a-key"
ANSI = re.compile(r"\x1b\[[0-?]*[ -/]*[@-~]")


def check(ok, label):
    if not ok:
        raise AssertionError(label)


def environment(home, url):
    env = {k: os.environ[k] for k in ("SystemRoot", "WINDIR", "SystemDrive", "COMSPEC", "PATHEXT", "PATH") if k in os.environ}
    env.update({k: str(home) for k in ("HOME", "USERPROFILE", "TMP", "TEMP", "TMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "APPDATA", "LOCALAPPDATA")})
    env.update(OPENAI_API_KEY=API, OPENAI_ADMIN_KEY=ADMIN, OPENAI_BASE_URL=url, OPENAI_CLI_NO_AUTO_UPDATE="1",
               OPENAI_CLI_NO_UPDATE_CHECK="1", HTTP_PROXY=url, HTTPS_PROXY=url, NO_PROXY="127.0.0.1",
               TERM="xterm-256color", NO_COLOR="1", PAGER="cat", CI="1")
    return env


def normalized(blob):
    return " ".join(ANSI.sub("", blob.decode("utf-8", errors="replace")).split())


class Fixture(http.server.BaseHTTPRequestHandler):
    def log_message(self, *unused):
        pass

    def handle_one(self):
        try:
            path = urllib.parse.urlsplit(self.path)
            body = b""
            if self.headers.get("Transfer-Encoding", "").lower() == "chunked":
                data = io.BytesIO()
                while True:
                    size = int(self.rfile.readline().split(b";", 1)[0].strip(), 16)
                    if not size:
                        while self.rfile.readline() not in (b"\r\n", b""):
                            pass
                        break
                    data.write(self.rfile.read(size))
                    check(self.rfile.read(2) == b"\r\n", "invalid chunk terminator")
                body = data.getvalue()
            elif self.headers.get("Content-Length"):
                body = self.rfile.read(int(self.headers["Content-Length"]))
            request = (self.command, path.path, urllib.parse.parse_qs(path.query), self.headers, body)
            self.server.requests.append(request)
            response = self.server.reply(request)
            status = 200
        except Exception:
            self.server.bad = True
            response, status = {"error": {"message":"invalid synthetic fixture request"}}, 400
        payload = json.dumps(response).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(payload)))
        self.end_headers()
        self.wfile.write(payload)

    do_GET = do_POST = handle_one


@contextlib.contextmanager
def fixture(reply):
    with http.server.ThreadingHTTPServer(("127.0.0.1", 0),Fixture) as server:
        server.bad, server.requests, server.reply = False, [], reply
        thread = threading.Thread(target=server.serve_forever,daemon=True)
        thread.start()
        try:
            yield server, "http://127.0.0.1:" + str(server.server_port)
        finally:
            server.shutdown()
            thread.join()


def run(binary, args, home, url, data=b""):
    result=subprocess.run([str(binary), *args], input=data, capture_output=True,
                          cwd=home, env=environment(home,url), timeout=35)
    check(result.returncode == 0, "CLI exit " + str(result.returncode) + " for " + " ".join(args))
    check(not result.stderr.strip(), "unexpected stderr")
    return result.stdout


def posix_terminal(binary,args,home,url):
    import fcntl
    import pty
    import struct
    import termios
    import errno
    master,slave=pty.openpty()
    try:
        fcntl.ioctl(slave,termios.TIOCSWINSZ,struct.pack("HHHH",50,120,0,0))
        with subprocess.Popen([str(binary),*args],cwd=home,env=environment(home,url),
                              stdin=slave,stdout=slave,stderr=slave, start_new_session=True) as child:
            os.close(slave)
            slave=-1
            captured=bytearray()
            def collect():
                while True:
                    try:
                        block=os.read(master,65536)
                    except OSError as exc:
                        if exc.errno != errno.EIO:
                            raise
                        break
                    if not block:
                        break
                    captured.extend(block)
            reader=threading.Thread(target=collect,daemon=True)
            reader.start()
            try:
                check(child.wait(30)==0,"native PTY help failed")
            finally:
                if child.poll() is None:
                    child.kill()
                    child.wait()
            reader.join(5)
            check(not reader.is_alive(),"PTY remained open")
            return bytes(captured)
    finally:
        if slave >= 0:
            os.close(slave)
        os.close(master)


def windows_console(binary,args,home,url):
    # This branch runs as a worker inside its own native console.
    import msvcrt
    from ctypes import wintypes as w
    class Coord(ctypes.Structure):
        _fields_=[("x",ctypes.c_short),("y",ctypes.c_short)]
    class Info(ctypes.Structure):
        _fields_=[("size",Coord),("cursor",Coord),("attrs",w.WORD),("window",w.SMALL_RECT),("maximum",Coord)]
    k=ctypes.WinDLL("kernel32",use_last_error=True)
    k.CreateFileW.argtypes = [w.LPCWSTR,w.DWORD,w.DWORD,ctypes.c_void_p,w.DWORD,w.DWORD,w.HANDLE]
    k.CreateFileW.restype = w.HANDLE
    k.GetConsoleScreenBufferInfo.argtypes = [w.HANDLE,ctypes.POINTER(Info)]
    k.SetConsoleScreenBufferSize.argtypes = [w.HANDLE,Coord]
    k.ReadConsoleOutputCharacterW.argtypes = [w.HANDLE,w.LPWSTR,w.DWORD,Coord,ctypes.POINTER(w.DWORD)]
    # Python's WindowsConsoleIO forbids opening a console for reading and writing.
    raw_handle=k.CreateFileW("CONOUT$",0xc0000000,3,None,3,0,None)
    if raw_handle is None or raw_handle == ctypes.c_void_p(-1).value:
        raise ctypes.WinError(ctypes.get_last_error())
    output_fd=msvcrt.open_osfhandle(raw_handle,os.O_WRONLY | os.O_BINARY)
    with os.fdopen(output_fd,"wb",buffering=0) as out, open("CONIN$","rb",buffering=0) as inp:
        handle=w.HANDLE(raw_handle)
        def dims():
            value=Info()
            check(k.GetConsoleScreenBufferInfo(handle,ctypes.byref(value)),"console dimensions unavailable")
            return value
        before=dims()
        check(k.SetConsoleScreenBufferSize(handle,Coord(max(before.size.x,120),max(before.size.y,500))),"resize native test console")
        # A new worker console has no shell prompt or prior output.
        check(subprocess.run([str(binary),*args],cwd=home,env=environment(home,url),stdin=inp,stdout=out,stderr=out,
                             timeout=30).returncode==0,"native console help failed")
        info=dims()
        width=info.size.x
        length=width*min(info.size.y,info.cursor.y+2)
        text=ctypes.create_unicode_buffer(length+1)
        count=w.DWORD()
        check(k.ReadConsoleOutputCharacterW(handle,text,length,Coord(0,0),ctypes.byref(count)),"read native screen")
        chars=text[:count.value]
        return "\n".join(chars[i:i+width].rstrip() for i in range(0,len(chars),width)).encode("utf-8")


def terminal(binary,args,home,url):
    if os.name != "nt":
        return posix_terminal(binary,args,home,url)
    screen=Path(home)/"private-console-screen"
    screen.unlink(missing_ok=True)
    outcome=subprocess.run([sys.executable,"-I","-B",str(Path(__file__).resolve()),"--windows-worker",
                    str(binary),str(home),url,str(screen),*args],cwd=home,env=environment(home,url),
                   creationflags=subprocess.CREATE_NEW_CONSOLE,timeout=35)
    if outcome.returncode:
        detail=screen.read_text(encoding="utf-8") if screen.exists() else "worker exited before console capture"
        raise AssertionError(detail)
    return screen.read_bytes()


def check_help(binary,home):
    routes=[["admin","external-storage","validate"],["admin","organization","external-storage","validate"],
            ["admin:organization:external-storage","validate"]]
    with fixture(lambda _: {}) as (server,url):
        for route in routes:
            for args in (route+["--help"],["help","--all"]+route):
                text=normalized(run(binary,args,home,url))
                check(SUMMARY in text and "--external-storage-id" in text,"missing storage validation help")
        for route in (["skills","create"],["skills","versions","create"]):
            for args in (route+["--help"],["help","--all"]+route):
                check(ZIP_HELP in normalized(run(binary,args,home,url)),"missing sibling ZIP help")
        for args in (routes[0]+["--help"],["help","--all"]+routes[0]):
            text=normalized(terminal(binary,args,home,url))
            check(SUMMARY in text and "--external-storage-id" in text,"missing storage validation in terminal")
        check(not server.requests,"help made a request")
    return {"redirected_help_commands":10,"terminal_help_commands":2,"api_requests":0,
            "terminal":"private Win32 console" if os.name=="nt" else "native pseudoterminal"}


def zip_bytes():
    stream=io.BytesIO()
    with zipfile.ZipFile(stream,"w",compression=zipfile.ZIP_DEFLATED) as archive:
        archive.writestr("demo/SKILL.md","---\nname: demo\ndescription: synthetic zip\n---\n")
        archive.writestr("demo/.fixture",bytes(range(256))*31)
    return stream.getvalue()


def check_zip(binary,home):
    blob=zip_bytes()
    filename="fixture synthetic.ZIP"
    (Path(home)/filename).write_bytes(blob)
    count=0
    for version in (False,True):
        route=["skills","versions","create","skill_demo","--default=false"] if version else ["skills","create"]
        expected_path="/v1/skills/skill_demo/versions" if version else "/v1/skills"
        for pipe in (False,True):
            with fixture(lambda _: {"id":"skill_demo"}) as (server,url):
                raw=run(binary,["--format","json",*route,"--files","-" if pipe else filename],
                        home,url+"/v1",blob if pipe else b"")
                check(json.loads(raw)=={"id":"skill_demo"},"unexpected ZIP command response")
                check(not server.bad and len(server.requests)==1,"ZIP request count")
                method,path,query,headers,body=server.requests[0]
                check((method,path,query)==("POST",expected_path,{}),"wrong ZIP route")
                wire=BytesParser(policy=email.policy.default).parsebytes(
                    b"Content-Type: "+headers["Content-Type"].encode("ascii")+b"\r\n\r\n"+body)
                check(wire.is_multipart(),"ZIP upload was not multipart")
                parts=list(wire.iter_parts())
                files=[x for x in parts if x.get_param("name",header="content-disposition")=="files"]
                check(len(files)==1 and files[0].get_filename()==("skill.zip" if pipe else filename),"ZIP filename or count")
                check(files[0].get_content_type()=="application/zip" and files[0].get_payload(decode=True)==blob,"ZIP payload mismatch")
                fields={x.get_param("name",header="content-disposition"):x.get_payload(decode=True) for x in parts if x not in files}
                check(fields==({"default":b"false"} if version else {}),"ZIP metadata mismatch")
                count+=1
    return {"routes":2,"named_zip_uploads":2,"stdin_pipe_zip_uploads":2,"multipart_requests":count}


def check_keys(binary,home):
    total=0
    for route,path,kind,heading in (
        (["admin","admin-api-keys"],"/v1/organization/admin_api_keys","organization.admin_api_key","organization Admin-key endpoint"),
        (["projects","api-keys"],"/v1/organization/projects/proj_inventory/api_keys","organization.project.api_key","proj_inventory"),
        (["projects","service-accounts"],"/v1/organization/projects/proj_inventory/service_accounts","organization.project.service_account","proj_inventory")):
        def item(id):
            return {"id":id,"object":kind,"name":"Synthetic inventory","value":SENTINEL,
                    "api_key":{"value":SENTINEL},"future_metadata":{"preserved":True}}
        def reply(req):
            verb,p,q,headers,body=req
            check(verb=="GET" and not body and headers["Authorization"]=="Bearer "+ADMIN,"credential or method")
            if p==path+"/"+PAGE_ONE:
                check(not q,"retrieve query")
                return item(PAGE_ONE)
            check(p==path and q.get("limit")==["1"] and set(q)<= {"limit","after"},"list query or scope")
            cursor=q.get("after",[""])[0]
            check(cursor in ("",PAGE_ONE),"unexpected cursor")
            id=PAGE_TWO if cursor else PAGE_ONE
            return {"object":"list","data":[item(id)],"has_more":not cursor,"first_id":id,"last_id":id}
        with fixture(reply) as (server,url):
            scope=[] if kind=="organization.admin_api_key" else ["proj_inventory"]
            text=run(binary,["--format","text",*route,"list",*scope,"--limit","1","--max-items=-1"],home,url+"/v1").decode("utf-8")
            check(PAGE_ONE in text and PAGE_TWO in text and SENTINEL not in text and heading in text,"readable paged scope or masking")
            found=json.loads(run(binary,["--format","json",*route,"retrieve",*scope,PAGE_ONE],home,url+"/v1"))
            check(found==item(PAGE_ONE),"explicit JSON retrieve lost fields")
            check(not server.bad and len(server.requests)==3,"inventory request count")
            total+=3
    return {"inventory_scopes":3,"text_paged_lists":3,"json_retrieves":3,"get_requests":total}


def main():
    if len(sys.argv)>1 and sys.argv[1]=="--windows-worker":
        binary,home,url,screen,*args=sys.argv[2:]
        try:
            Path(screen).write_bytes(windows_console(binary,args,home,url))
        except Exception as exc:
            Path(screen).write_text(type(exc).__name__ + ": " + str(exc), encoding="utf-8")
            raise
        return
    parser=argparse.ArgumentParser()
    parser.add_argument("--pr",required=True,choices=("417","421","422"))
    parser.add_argument("--binary",required=True,type=Path)
    args=parser.parse_args()
    binary=args.binary.resolve(strict=True)
    with tempfile.TemporaryDirectory() as home:
        results={"417":check_help,"421":check_zip,"422":check_keys}[args.pr](binary,Path(home))
    print(json.dumps({"status":"passed","pr":int(args.pr),"system":platform.system(),"machine":platform.machine(),
                      "binary_sha256":hashlib.sha256(binary.read_bytes()).hexdigest(),"results":results},sort_keys=True))


if __name__=="__main__":
    main()
