#!/usr/bin/env python3
"""Optional local MGP visual fidelity gate. See MGP-FIDELITY.md."""
import argparse
import hashlib
import json
import re
import sys
from collections import Counter
from pathlib import Path

POLICY = {
    "id": "mgp-rgba-v1",
    "max_channel_delta": 8,
    "max_changed_per_million": 1_000,   # 0.10% of the whole image
    "tile_size": 64,
    "max_tile_changed_per_million": 40_000,   # 4.00% of any tile
    "max_pixels": 16_000_000,
}
HASH = re.compile(r"[0-9a-f]{64}")
SETTINGS = {
    "viewportWidth", "viewportHeight", "dpr", "zoom", "originX", "originY",
    "fit", "visualState",
}


def fail(message):
    raise ValueError(message)


def read_json(path):
    # Reject repeats instead of letting an override silently alter provenance.
    def object_pairs(pairs):
        obj = {}
        for key, value in pairs:
            if key in obj:
                fail(f"duplicate JSON key: {key}")
            obj[key] = value
        return obj

    return json.loads(path.read_text(encoding="utf-8"), object_pairs_hook=object_pairs)


def digest(path):
    with path.open("rb") as handle:
        return hashlib.file_digest(handle, "sha256").hexdigest()


def path_at(manifest, relative):
    if not isinstance(relative, str) or not relative.strip():
        fail("missing file path")
    path = (manifest.parent / relative).resolve(strict=True)
    if not path.is_file():
        fail("capture or drawing is not a regular file")
    return path


def nonempty(value):
    return isinstance(value, str) and bool(value.strip())


def by_hash(records, label):
    if not isinstance(records, list) or not records:
        fail(f"{label} is missing or empty")
    result = {}
    for record in records:
        if not isinstance(record, dict) or not HASH.fullmatch(str(record.get("sha256", ""))):
            fail(f"{label} contains an invalid drawing SHA-256")
        key = record["sha256"]
        if key in result:
            fail(f"{label} repeats drawing SHA-256 {key}")
        result[key] = record
    return result


def settings(value):
    if not isinstance(value, dict) or set(value) != SETTINGS:
        fail("capture settings must match schema (viewport, DPR, zoom, origin, fit and visual state)")
    for key in ("viewportWidth", "viewportHeight"):
        if type(value[key]) is not int or not 1 <= value[key] <= 16_000:
            fail(f"invalid {key}")
    for key, lower, upper in (("dpr", 0.25, 8), ("zoom", 0.01, 100),
                              ("originX", -10_000_000, 10_000_000),
                              ("originY", -10_000_000, 10_000_000)):
        item = value[key]
        if type(item) not in (float, int) or not lower <= item <= upper:
            fail(f"invalid {key}")
    if value["fit"] not in ("actual-size", "contain", "manual") or not nonempty(value["visualState"]):
        fail("invalid fit or visualState")
    return value


def inspect_capture(capture, manifest, kind, drawing_hash):
    if not isinstance(capture, dict):
        fail(f"missing {kind} capture")
    if capture.get("kind") != kind or capture.get("drawingSha256") != drawing_hash:
        fail(f"{kind} capture provenance or drawing SHA-256 does not match inventory")
    if not all(nonempty(capture.get(field)) for field in ("renderer", "drawingVersion", "provenance")):
        fail(f"{kind} capture needs renderer, drawingVersion and provenance")
    if capture.get("colorSpace") != "sRGB":
        fail(f"{kind} capture must declare sRGB")
    if kind == "owner-original" and capture.get("ownerAttestsOriginal") is not True:
        fail("owner must attest that the reference is an actual original-system capture")
    if kind == "mini-scada-published" and not nonempty(capture.get("publishedVersion")):
        fail("runtime capture is missing its published version")
    config = settings(capture.get("settings"))
    image_path = path_at(manifest, capture.get("path"))
    if image_path.suffix.lower() != ".png" or digest(image_path) != capture.get("sha256"):
        fail(f"{kind} PNG suffix or SHA-256 mismatch")
    return image_path, config


def open_capture(path, config, Image):
    width = config["viewportWidth"] * config["dpr"]
    height = config["viewportHeight"] * config["dpr"]
    if not width == int(width) or not height == int(height):
        fail("CSS viewport × DPR must yield integer pixel dimensions")
    expected = (int(width), int(height))
    if expected[0] * expected[1] > POLICY["max_pixels"]:
        fail("capture exceeds pixel limit")
    # Pillow may decode truecolor 16-bit PNG as RGB; check the file header too.
    with path.open("rb") as handle:
        header = handle.read(29)
    if (len(header) < 29 or header[:8] != b"\x89PNG\r\n\x1a\n"
            or header[12:16] != b"IHDR" or header[24] != 8 or header[25] not in (2, 6)):
        fail("capture must use 8-bit RGB or RGBA PNG")
    with Image.open(path) as image:
        if image.format != "PNG" or image.size != expected or getattr(image, "n_frames", 1) != 1:
            fail(f"expected static PNG of {expected[0]}x{expected[1]}, got {image.format} {image.size}")
        if image.mode not in ("RGB", "RGBA"):
            fail("capture must use 8-bit RGB or RGBA (no palette/indexed/16-bit image)")
        return image.convert("RGBA")


def compare(reference, candidate, ImageChops):
    # A pixel changed if any RGBA channel exceeds the fixed inclusive noise floor.
    maximums = ImageChops.difference(reference, candidate).split()
    combined = maximums[0]
    for channel in maximums[1:]:
        combined = ImageChops.lighter(combined, channel)
    noise = POLICY["max_channel_delta"]
    changed = combined.point([0 if value <= noise else 255 for value in range(256)])
    width, height = changed.size
    size = POLICY["tile_size"]
    count = changed.histogram()[255]
    total = width * height
    tiles_failed = 0
    worst = {"x": 0, "y": 0, "changed": 0, "pixels": min(size, width) * min(size, height)}
    for y in range(0, height, size):
        for x in range(0, width, size):
            right, bottom = min(x + size, width), min(y + size, height)
            pixels = (right - x) * (bottom - y)
            tile_count = changed.crop((x, y, right, bottom)).histogram()[255]
            if tile_count * worst["pixels"] > worst["changed"] * pixels:
                worst = {"x": x, "y": y, "changed": tile_count, "pixels": pixels}
            if tile_count * 1_000_000 > POLICY["max_tile_changed_per_million"] * pixels:
                tiles_failed += 1
    return {
        "changedPixels": count, "pixels": total, "changedPercent": round(100 * count / total, 6),
        "maxChannelDelta": combined.getextrema()[1], "changedBoundingBox": changed.getbbox(),
        "tilesAboveLimit": tiles_failed, "worstTile": worst,
        "withinTolerance": count * 1_000_000 <= POLICY["max_changed_per_million"] * total and not tiles_failed,
    }


def run(inventory_path, manifest_path, Image, ImageChops):
    inventory = by_hash(read_json(inventory_path), "inventory")
    manifest = read_json(manifest_path)
    if not isinstance(manifest, dict) or set(manifest) != {"schemaVersion", "policy", "pairs"}:
        fail("invalid fidelity manifest")
    if type(manifest["schemaVersion"]) is not int or manifest["schemaVersion"] != 1 or manifest["policy"] != POLICY["id"]:
        fail("unsupported fidelity manifest version or policy")
    # An explicitly empty array should show per-drawing blocked evidence, never a green run.
    pairs = {} if manifest["pairs"] == [] else by_hash(manifest["pairs"], "capture pairs")
    results = []
    used = set()
    for drawing_hash, expected in inventory.items():
        entry = {"name": expected.get("name"), "sha256": drawing_hash}
        results.append(entry)
        try:
            drawing = path_at(inventory_path, expected.get("path"))
            if (expected.get("name") != drawing.name or drawing.suffix.lower() != ".mgp"
                    or type(expected.get("bytes")) is not int or drawing.stat().st_size != expected["bytes"]
                    or digest(drawing) != drawing_hash):
                fail("inventory MGP filename, byte count or SHA-256 mismatch")
            pair = pairs.get(drawing_hash)
            if pair is None:
                fail("missing owner-original and published-runtime capture pair")
            reference, candidate = pair.get("reference"), pair.get("candidate")
            reference_path, reference_settings = inspect_capture(reference, manifest_path, "owner-original", drawing_hash)
            candidate_path, candidate_settings = inspect_capture(candidate, manifest_path, "mini-scada-published", drawing_hash)
            if reference_settings != candidate_settings or reference["drawingVersion"] != candidate["drawingVersion"]:
                fail("capture settings or drawingVersion mismatch")
            identities = {(path.stat().st_dev, path.stat().st_ino) for path in (reference_path, candidate_path)}
            if len(identities) != 2 or identities & used:
                fail("reference and candidate must be distinct and not reused from another drawing")
            used.update(identities)
            entry.update({
                "drawingVersion": reference["drawingVersion"], "settings": reference_settings,
                "referenceSha256": reference["sha256"], "referenceRenderer": reference["renderer"],
                "candidateSha256": candidate["sha256"], "candidateRenderer": candidate["renderer"],
                "publishedVersion": candidate["publishedVersion"],
            })
            result = compare(open_capture(reference_path, reference_settings, Image),
                             open_capture(candidate_path, candidate_settings, Image), ImageChops)
            entry["metrics"] = result
            entry["status"] = "pass" if result["withinTolerance"] else "visual-diff"
        except (OSError, ValueError, Image.DecompressionBombError) as error:
            entry.update(status="invalid-evidence", reason=str(error))
    for drawing_hash in sorted(pairs.keys() - inventory.keys()):
        results.append({"sha256": drawing_hash, "status": "invalid-evidence", "reason": "capture for non-inventory drawing"})
    counts = dict(Counter(result["status"] for result in results))
    return {
        "policy": POLICY, "inventoryCount": len(inventory), "counts": counts,
        "passed": counts.get("pass", 0) == len(results), "results": results,
    }


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--inventory", type=Path, required=True, help="expected local MGP inventory")
    parser.add_argument("--captures", type=Path, required=True, help="local owner/candidate capture manifest")
    args = parser.parse_args()
    try:
        from PIL import Image, ImageChops
    except ImportError:
        parser.exit(2, "Optional fidelity gate requires locally available Pillow.\n")
    try:
        evidence = run(args.inventory, args.captures, Image, ImageChops)
    except (OSError, ValueError) as error:
        evidence = {"passed": False, "policy": POLICY, "error": str(error), "results": []}
        print(json.dumps(evidence, ensure_ascii=False, indent=2))
        return 2
    print(json.dumps(evidence, ensure_ascii=False, indent=2))
    return 0 if evidence["passed"] else 1


if __name__ == "__main__":
    sys.exit(main())
