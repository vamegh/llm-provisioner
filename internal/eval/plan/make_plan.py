#!/usr/bin/env python3
# Builds plan.md (the plan test document of llm-provision eval) from plan-head.md and the change log in log1.py and
# log2.py: numbers the log entries L001, L002, ... and replaces every {label} with the number of the labelled entry.
# Run from this folder: python3 make_plan.py
import re, sys, textwrap
from log1 import LOG1
from log2 import LOG2
from log3 import LOG3
from log4 import LOG4
from log5 import LOG5
from log6 import LOG6

log = sorted(LOG1 + LOG2 + LOG3 + LOG4 + LOG5 + LOG6, key=lambda e: e[0])  # stable: equal times keep their order
labels = {}
for i, (when, text, label) in enumerate(log, 1):
    if label:
        if label in labels:
            sys.exit("label used twice: " + label)
        labels[label] = "L%03d" % i
prev = ""
for when, _, _ in log:
    if when < prev:
        sys.exit("log not in date order at " + when)
    prev = when

def fill(s):
    def rep(m):
        k = m.group(1)
        if k not in labels:
            sys.exit("unknown label {" + k + "}")
        return labels[k]
    return re.sub(r"\{([a-z0-9]+)\}", rep, s)

out = [fill(open("plan-head.md").read()).rstrip("\n"), "", "## Change log (oldest first)", ""]
for i, (when, text, _) in enumerate(log, 1):
    head = "L%03d | %s | " % (i, when)
    lines = textwrap.wrap(fill(text), 118 - len(head), break_long_words=False, break_on_hyphens=False)
    out.append(head + lines[0])
    for l in lines[1:]:
        out.append(" " * (len(head) - 2) + "| " + l)
out.append("")
open("plan.md", "w").write("\n".join(out))
open("labels.txt", "w").write("\n".join("%s %s" % (v, k) for k, v in sorted(labels.items(), key=lambda x: x[1])) + "\n")
print("entries:", len(log), "bytes:", len("\n".join(out).encode()))
