"""Reference decoder for the differential tests.

Reads one base64-encoded document per line on stdin and prints one JSON
line per document: {"ok": true, "v": <tagged value>} or {"ok": false}.
The tagging follows toml-test; datetimes are printed canonically.
"""
import base64
import datetime
import json
import math
import sys
import tomllib


def clock(t):
    s = "%02d:%02d:%02d" % (t.hour, t.minute, t.second)
    if t.microsecond:
        s += (".%06d" % t.microsecond).rstrip("0")
    return s


def day(d):
    return "%04d-%02d-%02d" % (d.year, d.month, d.day)


def tag(v):
    if isinstance(v, dict):
        return {k: tag(x) for k, x in v.items()}
    if isinstance(v, list):
        return [tag(x) for x in v]
    if isinstance(v, bool):
        return {"type": "bool", "value": "true" if v else "false"}
    if isinstance(v, int):
        return {"type": "integer", "value": str(v)}
    if isinstance(v, float):
        if math.isnan(v):
            return {"type": "float", "value": "nan"}
        return {"type": "float", "value": repr(v)}
    if isinstance(v, str):
        return {"type": "string", "value": v}
    if isinstance(v, datetime.datetime):
        s = day(v) + "T" + clock(v)
        if v.tzinfo is None:
            return {"type": "datetime-local", "value": s}
        m = int(v.utcoffset().total_seconds() // 60)
        if m == 0:
            return {"type": "datetime", "value": s + "Z"}
        sign = "-" if m < 0 else "+"
        return {"type": "datetime", "value": "%s%s%02d:%02d" % (s, sign, abs(m) // 60, abs(m) % 60)}
    if isinstance(v, datetime.date):
        return {"type": "date-local", "value": day(v)}
    if isinstance(v, datetime.time):
        return {"type": "time-local", "value": clock(v)}
    raise TypeError(type(v))


def main():
    sys.set_int_max_str_digits(0)
    for line in sys.stdin:
        try:
            text = base64.b64decode(line).decode("utf-8")
            out = {"ok": True, "v": tag(tomllib.loads(text))}
        except (tomllib.TOMLDecodeError, UnicodeDecodeError) as e:
            out = {"ok": False, "e": str(e)}
        except RecursionError:
            out = {"ok": False, "e": "recursion limit"}
        sys.stdout.write(json.dumps(out) + "\n")


main()
