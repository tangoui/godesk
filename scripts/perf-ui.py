#!/usr/bin/env python3
"""Measure a prebuilt -tags tango_dev desktop binary through Tango automation."""

import argparse
import json
import os
from pathlib import Path
import socket
import struct
import subprocess
import time


def receive(conn, size):
    data = bytearray()
    while len(data) < size:
        chunk = conn.recv(size - len(data))
        if not chunk:
            raise EOFError("automation connection closed")
        data.extend(chunk)
    return data


def call(conn, op, **params):
    data = json.dumps(dict(id=1, op=op, **params)).encode()
    conn.sendall(struct.pack(">I", len(data)) + data)
    size, = struct.unpack(">I", receive(conn, 4))
    response = json.loads(receive(conn, size))
    if "error" in response:
        raise RuntimeError(response)
    return response


def until(find):
    end = time.monotonic() + 15
    while time.monotonic() < end:
        if result := find():
            return result
        time.sleep(0.005)
    raise TimeoutError("UI marker did not appear")


def measure(binary, output, port, allow_remote, sample_idle):
    output.mkdir()
    cfg = output / "cfg"
    cfg.mkdir()
    (cfg / "kkdesk.json").write_text(json.dumps({
        "version": 1,
        "settings": {"allowRemote": allow_remote, "port": port},
        "devices": [{"id": "d1", "name": "UI perf fixture", "addr": f"127.0.0.1:{port}"}],
    }))
    token = output / "automation.json"
    env = dict(os.environ, TANGO_LAUNCH_BACKGROUND="1", TANGO_AUTOMATION="127.0.0.1:0",
               TANGO_AUTOMATION_TOKEN_FILE=str(token), KKDESK_CONFIG_DIR=str(cfg))
    with (output / "desktop.log").open("w") as log:
        start = time.monotonic_ns()
        proc = subprocess.Popen([binary], env=env, stdout=log, stderr=log)
        try:
            channel = until(lambda: token.is_file() and json.loads(token.read_text()))
            host, port = channel["addr"].removeprefix("tcp:").rsplit(":", 1)
            with socket.create_connection((host, int(port)), timeout=15) as conn:
                call(conn, "hello", token=channel["token"])
                window = until(lambda: next((w["id"] for w in call(conn, "windows").get("windows", [])
                                             if w["title"] == "kkdesk" and w["visible"]), None))
                def find(name, role="", op="find", contains=False):
                    query = {"name": name, "role": role}
                    if contains:
                        query = {"contains": name, "role": role}
                    action = {"action": "press"} if op == "action" else {}
                    return call(conn, op, window=window, query=query, timeoutMs=10000, **action)

                def elapsed(since):
                    return round((time.monotonic_ns() - since) / 1e6, 2)

                find("对方地址", "textbox")
                values = {"main_ms": elapsed(start)}
                for tab, marker, role in [
                    ("我的设备", "UI perf fixture", "row"),
                    ("设置", "固定密码", "textbox"),
                    ("文件传输", "连接并传文件", "button"),
                ]:
                    begin = time.monotonic_ns()
                    find(tab, "menuitem", "action")
                    find(marker, role, contains=role == "row")
                    values[tab + "_ms"] = elapsed(begin)
                    if tab == "我的设备":
                        values["devices_since_exec_ms"] = elapsed(start)
                if sample_idle:
                    find("连接", "menuitem", "action")
                    for _ in range(sample_idle):
                        with (output / "idle.txt").open("a") as idle:
                            subprocess.run(["ps", "-p", str(proc.pid), "-o", "pid=,%cpu=,rss="],
                                           stdout=idle, check=True)
                        time.sleep(2)
                call(conn, "quit")
                return values
        finally:
            try:
                if proc.poll() is None:
                    proc.terminate()
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
            token.unlink(missing_ok=True)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("binary", type=lambda p: str(Path(p).resolve()))
    parser.add_argument("output", type=lambda p: Path(p).resolve())
    parser.add_argument("--runs", type=int, default=7)
    parser.add_argument("--port", type=int, default=22930)
    parser.add_argument("--allow-remote", action="store_true")
    parser.add_argument("--idle-samples", type=int, default=0, help="two seconds per sample in the last run")
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    for i in range(args.runs):
        stats = measure(args.binary, args.output / str(i + 1), args.port, args.allow_remote,
                        args.idle_samples if i + 1 == args.runs else 0)
        print(json.dumps(dict(run=i + 1, load=os.getloadavg(), **stats), ensure_ascii=False), flush=True)


if __name__ == "__main__":
    main()
