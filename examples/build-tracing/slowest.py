import json
import sys

for path in sys.argv[1:] or ["first.jsonl", "second.jsonl"]:
    calls = []
    with open(path, encoding="utf-8") as trace:
        for line in trace:
            for resource in json.loads(line)["resourceSpans"]:
                for scope in resource["scopeSpans"]:
                    for span in scope["spans"]:
                        name = span["name"]
                        if name.split(" ", 1)[0] in ("compile", "link"):
                            ns = int(span["endTimeUnixNano"]) - int(span["startTimeUnixNano"])
                            calls.append((ns / 1e6, name))
    print(path)
    for ms, name in sorted(calls, reverse=True)[:5]:
        print(f"{ms:9.2f} ms  {name}")
