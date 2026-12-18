"""Generate local article copies from public exports. No database or network access."""
import argparse
import copy
import hashlib
import json
from pathlib import Path

PLAN = json.loads(Path(__file__).with_name("changes.json").read_text(encoding="utf-8"))


def sha(text):
    return hashlib.sha256(text.encode("utf-8")).hexdigest()


def revise(article, change, reverse=False):
    # Keep all attributes, including other languages and publication dates.
    if (article.get("type") != "blog" or article.get("title", {}).get("zh-CN") != change["title"]
            or any(article.get(k) != change[k] for k in ("id", "slug", "published_at"))):
        raise ValueError("Article identity changed: " + change["slug"])
    before, after = ("after", "before") if reverse else ("before", "after")
    content = article["content"]["zh-CN"]
    if sha(content) != change[before + "_sha256"]:
        raise ValueError("Content changed since review: " + change["slug"])
    for pair in (reversed(change["edits"]) if reverse else change["edits"]):
        if content.count(pair[before]) != 1:
            raise ValueError("Missing or ambiguous fragment: " + change["slug"])
        content = content.replace(pair[before], pair[after], 1)
    if sha(content) != change[after + "_sha256"]:
        raise ValueError("Unexpected result: " + change["slug"])
    result = copy.deepcopy(article)
    result["content"]["zh-CN"] = content
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("source", type=Path, help="Directory with one <slug>.json per post")
    parser.add_argument("out", type=Path, help="New local directory")
    parser.add_argument("--reverse", action="store_true")
    args = parser.parse_args()
    outputs = {}
    for change in PLAN["documents"]:
        key = change["slug"]
        raw = json.loads((args.source / (key + ".json")).read_text(encoding="utf-8-sig"))
        doc = raw["data"] if "data" in raw else raw
        updated = revise(doc, change, args.reverse)
        if revise(updated, change, not args.reverse) != doc:
            raise ValueError("Round trip failed: " + key)
        outputs[key] = updated
    # Only create files after all sources have passed the checks. Never overwrite an export.
    args.out.mkdir(parents=True, exist_ok=False)
    for key, doc in outputs.items():
        (args.out / (key + ".json")).write_text(
            json.dumps(doc, ensure_ascii=False, indent=2), encoding="utf-8")
        (args.out / (key + ".html")).write_text(doc["content"]["zh-CN"], encoding="utf-8")


if __name__ == "__main__":
    main()
