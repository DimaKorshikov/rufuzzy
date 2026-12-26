"""Example 11: Two-stage SKU verification (model retrieval via rufuzzy + tri-state kit & direction gate).

Demonstrates client-side composition over rufuzzy without turning the core library into a
domain catalog parser:
  Stage 1 (Model Retrieval): RuFuzzyIndex(profile="product") finds model family candidates
          using a stripped model query and maps model keys to lists of SKU records
          (no exact_map overwrite).
  Stage 2 (SKU Gate): Deterministic 3-outcome verifier (MERGE / REJECT / ABSTAIN) checks
          explicit conflicts BEFORE positive merges (MPN, 2-bit evidence kit parser with
          ambiguity blocking, canonicalized connector direction sets), preventing transitive
          cluster merges through underspecified titles, ambiguous kits, or one-sided MPNs.
"""
from __future__ import annotations

import re
import sys
from dataclasses import dataclass
from pathlib import Path

ROOT = Path(__file__).resolve().parents[2]
sys.path.insert(0, str(ROOT / "python"))

from rufuzzy import RuFuzzy, RuFuzzyIndex, check_version  # noqa: E402


@dataclass(frozen=True)
class SkuRecord:
    sku_id: str
    title: str
    mpn: str = ""


_CONNECTOR_RE = re.compile(
    r"\b(?:usb\s*type[\s-]*c|type[\s-]*c|usb[\s-]*c|usb\s*type[\s-]*a|type[\s-]*a|usb[\s-]*a|"
    r"displayport|dp|hdmi|vga|dvi)\b",
    re.IGNORECASE,
)

_KIT_TAIL_RE = re.compile(
    r"\b(?:solo|тушка|без\s+акб.*|без\s+аккумулятор.*|без\s+зу.*|без\s+зарядн.*|"
    r"с\s+(?:\d+\s+)?акб.*|с\s+(?:\d+\s+)?аккумулятор.*|аккумулятор\w*\s+не\s+(?:входит|входят).*|"
    r"зарядн\w*\s+(?:устройств\w*\s+)?не\s+(?:входит|входят).*)\s*$",
    re.IGNORECASE,
)

_BAT = re.compile(r"акб|аккумулятор(?:а|у|ом|е|ы|ов|ам|ами|ах)?")
_ZU = re.compile(r"зарядн(?:ое|ого|ому|ым|ом|ые|ых|ыми)")
_DEV = re.compile(r"устройств(?:о|а|у|ом|е|ам|ами|ах)?")

_PACK = r"\b\d+\s*[xх×]\s*\d+(?:[.,]\d+)?\s*(?:ah|ач)\b"
_SPEC = r"\bна\s+\d+(?:[.,]\d+)?\s*(?:ач|ah|в|v|вт|w|мач|mah|втч|wh)\b"
_LEX = re.compile(rf"(?P<pack>{_PACK})|(?P<spec>{_SPEC})|\w+|[+,;.!?]")

_VERBS = set(
    (
        "входит входят поставляется поставляются идет идут "
        "комплектуется комплектуются прилагается прилагаются "
        "включен включена включено включены"
    ).split()
)

_PREP = {"с": 1, "со": 1, "без": 2}


def strip_kit_tail_for_model_search(title: str) -> str:
    """Strip kit clauses only for Stage 1 model retrieval; Stage 2 always inspects raw title."""
    cleaned = _KIT_TAIL_RE.sub("", title).strip(" ,;-")
    return cleaned or title


def _kit(title: str) -> tuple[dict[str, str], bool]:
    """Parse kit evidence into 2-bit masks per component: 00=unknown, 01=present, 10=absent, 11=ambiguous."""
    s = " ".join(title.casefold().replace("ё", "е").split())
    t = ["#" + m.lastgroup if m.lastgroup else m[0] for m in _LEX.finditer(s)]
    bits = {"battery": 0, "charger": 0}
    n = len(t)
    t += [""] * 3

    def item(j: int) -> tuple[str, int]:
        if t[j].isdigit():
            j += 1
        w = t[j]
        if w == "#pack" or _BAT.fullmatch(w):
            return "battery", j + 1
        if w == "зу":
            return "charger", j + 1
        if _ZU.fullmatch(w):
            if _DEV.fullmatch(t[j + 1]):
                return "charger", j + 2
            if t[j + 1] in (
                "",
                "и",
                "+",
                ",",
                ";",
                ".",
                "!",
                "?",
                "не",
                "с",
                "со",
                "без",
                "или",
                "#spec",
            ):
                return "charger", j + 1
        return "", j

    i = 0
    while i < n:
        if t[i] in ("solo", "тушка"):
            for k in bits:
                bits[k] |= 2
            i += 1
            continue

        sign = _PREP.get(t[i], 0)
        j = i + int(bool(sign) or t[i] == "+")
        key, end = item(j)
        if not key:
            i += 1
            continue

        group = {key}
        implied = t[i] == "+" or t[j] == "#pack"
        ambiguous = False

        while True:
            if t[end] == "#spec":
                end += 1
            if t[end] not in ("и", "+", "или"):
                break
            nxt_key, nxt_end = item(end + 1)
            if not nxt_key:
                break
            ambiguous |= t[end] == "или"
            implied |= t[end] == "+" or t[end + 1] == "#pack"
            group.add(nxt_key)
            end = nxt_end

        if t[end : end + 2] == ["в", "комплект"]:
            end += 2

        if t[end] == "не":
            sign = 2 if t[end + 1] in _VERBS and sign != 2 else 3
        elif not sign and implied:
            sign = 1

        for k in group:
            bits[k] |= 3 if ambiguous else sign

        i = end

    state = {k: {1: "present", 2: "absent"}.get(v, "unknown") for k, v in bits.items()}
    return state, 3 in bits.values()


def extract_kit_state(title: str) -> dict[str, str]:
    """Extract tri-state kit completeness (present / absent / unknown) from a raw title."""
    return _kit(title)[0]


def _canon_connector(raw: str) -> str:
    tok = re.sub(r"[\s-]+", "", raw.lower())
    if tok in ("dp", "displayport"):
        return "displayport"
    if tok in ("usbc", "usbtypec", "typec"):
        return "usb-c"
    if tok in ("usba", "usbtypea", "typea"):
        return "usb-a"
    return tok


def _extract_connector_set(part: str) -> frozenset[str]:
    return frozenset(_canon_connector(m.group(0)) for m in _CONNECTOR_RE.finditer(part))


def extract_direction(title: str) -> tuple[str, frozenset[str], frozenset[str]]:
    """Extract canonicalized connector direction sets: ('uni'|'bi'|'unknown', src_set, dst_set)."""
    s = title.lower()
    bi_match = re.search(r"(?:↔|⇔|<->|<=>)", s)
    if bi_match:
        left = _extract_connector_set(s[: bi_match.start()])
        right = _extract_connector_set(s[bi_match.end() :])
        if left and right:
            both = left | right
            return ("bi", both, both)
        return ("unknown", frozenset(), frozenset())

    arrow_matches = list(re.finditer(r"(?:→|⟶|⇒|->|←|⟵|⇐|<-)", s))
    if len(arrow_matches) == 1:
        m = arrow_matches[0]
        raw_left, raw_right = s[: m.start()], s[m.end() :]
        if m.group(0) in ("←", "⟵", "⇐", "<-"):
            raw_left, raw_right = raw_right, raw_left
        left = _extract_connector_set(raw_left)
        right = _extract_connector_set(raw_right)
        if left and right:
            return ("uni", left, right)
        return ("unknown", frozenset(), frozenset())
    if len(arrow_matches) > 1:
        return ("unknown", frozenset(), frozenset())

    m_ru = re.search(r"\bс\s+(.+?)\s+на\s+(.+)$", s)
    if m_ru:
        left = _extract_connector_set(m_ru.group(1))
        right = _extract_connector_set(m_ru.group(2))
        if left and right:
            return ("uni", left, right)
    return ("unknown", frozenset(), frozenset())


def decide_sku_merge(a: SkuRecord, b: SkuRecord, model_score: float) -> tuple[str, str]:
    """Return (MERGE | REJECT | ABSTAIN, reason) for two candidate SKU records.

    Explicit conflicts (low model score, MPN mismatch, kit opposition, direction mismatch)
    are ALWAYS checked before any positive MERGE decision; ambiguous kits, one-sided MPNs,
    or unknown kit/direction always yield ABSTAIN to block transitive cluster bridges.
    """
    if model_score < 0.65:
        return ("REJECT", f"low_model_score={model_score:.3f}")

    # 1. Explicit conflicts first (never overridden by a matching MPN alone)
    if a.mpn and b.mpn and a.mpn != b.mpn:
        return ("REJECT", f"mpn_conflict({a.mpn}!={b.mpn})")

    kit_a, bad_a = _kit(a.title)
    kit_b, bad_b = _kit(b.title)
    for comp in ("battery", "charger"):
        va, vb = kit_a[comp], kit_b[comp]
        if va != "unknown" and vb != "unknown" and va != vb:
            return ("REJECT", f"kit_conflict:{comp}({va}!={vb})")

    dir_a, dir_b = extract_direction(a.title), extract_direction(b.title)
    if dir_a[0] == "uni" and dir_b[0] == "uni":
        if (dir_a[1], dir_a[2]) != (dir_b[1], dir_b[2]):
            a_lbl = f"{'+'.join(sorted(dir_a[1]))}->{'+'.join(sorted(dir_a[2]))}"
            b_lbl = f"{'+'.join(sorted(dir_b[1]))}->{'+'.join(sorted(dir_b[2]))}"
            return ("REJECT", f"direction_conflict({a_lbl}!={b_lbl})")
    elif dir_a[0] == "bi" and dir_b[0] == "bi":
        if dir_a[1] != dir_b[1]:
            return ("REJECT", "bidirectional_interface_mismatch")

    # 2. Ambiguous / underspecified attributes -> ABSTAIN (prevents transitive bridges)
    if bad_a or bad_b:
        return ("ABSTAIN", "ambiguous_kit")
    if bool(a.mpn) != bool(b.mpn):
        return ("ABSTAIN", "mpn_underspecified_needs_review")
    if any((kit_a[c] == "unknown") != (kit_b[c] == "unknown") for c in ("battery", "charger")):
        return ("ABSTAIN", "kit_underspecified_needs_review")
    if (dir_a[0] == "unknown") != (dir_b[0] == "unknown"):
        return ("ABSTAIN", "direction_underspecified_needs_review")
    if dir_a[0] != dir_b[0]:
        return ("ABSTAIN", f"direction_mode_diff({dir_a[0]}!={dir_b[0]})")

    # 3. Confirmed compatible evidence -> MERGE
    if a.mpn and b.mpn and a.mpn == b.mpn:
        return ("MERGE", f"mpn_match({a.mpn})")
    if dir_a[0] == "uni" and dir_b[0] == "uni":
        lbl = f"{'+'.join(sorted(dir_a[1]))}->{'+'.join(sorted(dir_a[2]))}"
        return ("MERGE", f"direction_match({lbl})")
    if dir_a[0] == "bi" and dir_b[0] == "bi":
        return ("MERGE", f"bidirectional_match({'+'.join(sorted(dir_a[1]))})")
    if all(kit_a[c] != "unknown" and kit_a[c] == kit_b[c] for c in ("battery", "charger")):
        return ("MERGE", "kit_match")
    return ("ABSTAIN", "insufficient_sku_evidence")


def main() -> None:
    info = check_version(min_version="0.5.8", expected_abi=1, expected_rules=13)
    print(f"[OK] rufuzzy {info['library_version']} (rules v{info['phonetic_rules_version']})")

    rf = RuFuzzy(profile="product")

    # 1. Verify core product guards inside rufuzzy on direct oppositions
    kit_conflict = rf.score("Bosch GSR 18V-55 без АКБ и ЗУ", "Bosch GSR 18V-55 с АКБ и ЗУ").score
    kit_spec = rf.score("Bosch GSR 18V-55 с АКБ на 2 Ач", "Bosch GSR 18V-55 без АКБ на 2 Ач").score
    kit_swap = rf.score(
        "Bosch GSR 18V-55 без зарядного, с аккумулятором",
        "Bosch GSR 18V-55 с зарядным, без аккумулятора",
    ).score
    kit_unknown = rf.score("Bosch GSR 18V-55", "Bosch GSR 18V-55 без аккумулятора").score
    dir_inv = rf.score("переходник DisplayPort → HDMI", "переходник HDMI → DisplayPort").score
    dir_usb = rf.score("кабель Type C → Type A", "кабель Type A → Type C").score
    dir_eq = rf.score("переходник DisplayPort → HDMI", "переходник с DisplayPort на HDMI").score
    assert kit_conflict < 0.65 and kit_spec < 0.65 and kit_swap < 0.65, (kit_conflict, kit_spec, kit_swap)
    assert kit_unknown >= 0.70, kit_unknown
    assert dir_inv < 0.60 and dir_usb < 0.70 and dir_eq >= 0.88, (dir_inv, dir_usb, dir_eq)
    print(
        f"[CORE] kit_conflict={kit_conflict:.3f} kit_spec={kit_spec:.3f} kit_swap={kit_swap:.3f} "
        f"kit_unknown={kit_unknown:.3f} dir_inv={dir_inv:.3f} dir_usb={dir_usb:.3f} dir_eq={dir_eq:.3f}"
    )

    # 2. Two-stage model retrieval -> SKU decision gate
    catalog = [
        SkuRecord("SKU-BOX", "Bosch GSR 18V-55 без АКБ и ЗУ", "06019H5202"),
        SkuRecord("SKU-KIT", "Bosch GSR 18V-55 с 2 аккумуляторами и зарядным устройством", "06019H5200"),
        SkuRecord("SKU-UNK", "Bosch GSR 18V-55"),
        SkuRecord("SKU-DP-HDMI", "переходник DisplayPort → HDMI"),
        SkuRecord("SKU-HDMI-DP", "переходник HDMI → DisplayPort"),
        SkuRecord("SKU-DIR-UNK", "переходник DisplayPort HDMI"),
    ]
    model_buckets: dict[str, list[SkuRecord]] = {
        "Bosch GSR 18V-55": catalog[:3],
        "переходник DisplayPort HDMI": catalog[3:],
    }
    model_names = list(model_buckets.keys())

    expected_probe_decisions: dict[str, dict[str, str]] = {
        "Q1": {"SKU-BOX": "ABSTAIN", "SKU-KIT": "REJECT", "SKU-UNK": "ABSTAIN"},
        "Q2": {"SKU-BOX": "ABSTAIN", "SKU-KIT": "REJECT", "SKU-UNK": "ABSTAIN"},
        "Q3": {"SKU-DP-HDMI": "MERGE", "SKU-HDMI-DP": "REJECT", "SKU-DIR-UNK": "ABSTAIN"},
        "Q4": {"SKU-DP-HDMI": "ABSTAIN", "SKU-HDMI-DP": "ABSTAIN", "SKU-DIR-UNK": "ABSTAIN"},
    }

    with RuFuzzyIndex.build(model_names, profile="product") as idx:
        probes = [
            SkuRecord("Q1", "Bosch GSR 18V-55 Solo"),
            SkuRecord("Q2", "Bosch GSR 18V-55 аккумулятор не входит в комплект"),
            SkuRecord("Q3", "переходник с DisplayPort на HDMI"),
            SkuRecord("Q4", "переходник DisplayPort HDMI"),
        ]
        for q in probes:
            model_q = strip_kit_tail_for_model_search(q.title)
            hits = idx.search(model_q, top_k=1)
            assert hits, f"No model hit for {q.sku_id}: {model_q!r}"
            hit = hits[0]
            assert hit.score >= 0.80, f"Low model retrieval score for {q.sku_id}: {hit.score:.3f}"
            print(f"\nЗапрос {q.sku_id}: {q.title!r} -> модель {hit.text!r} (score={hit.score:.3f})")
            for cand in model_buckets[hit.text]:
                verdict, reason = decide_sku_merge(q, cand, hit.score)
                want = expected_probe_decisions[q.sku_id][cand.sku_id]
                assert verdict == want, f"{q.sku_id} vs {cand.sku_id}: got {verdict} ({reason}), want {want}"
                print(f"  [{verdict:7s}] {cand.sku_id:11s} ({reason})")

    # 3. Verify kit parser matrix, anti-bridge and edge-case invariants
    kit_matrix = [
        ("Bosch GSR 18V-55 без АКБ и зарядного устройства", "absent", "absent"),
        ("Bosch GSR 18V-55 без аккумулятора и ЗУ", "absent", "absent"),
        ("Bosch GSR 18V-55 без АКБ и  ЗУ", "absent", "absent"),
        ("Bosch GSR 18V-55 без АКБ + ЗУ", "absent", "absent"),
        ("Bosch GSR 18V-55 с АКБ и ЗУ", "present", "present"),
        ("Bosch GSR 18V-55 с АКБ и ЗУ не входят в комплект", "absent", "absent"),
        ("Bosch GSR 18V-55 АКБ и ЗУ не включены", "absent", "absent"),
        ("Bosch GSR 18V-55 с 2 аккумуляторами и зарядным устройством", "present", "present"),
        ("Bosch GSR 18V-55 без АКБ с зарядным устройством", "absent", "present"),
        ("Bosch GSR 18V-55 без зарядного, с аккумулятором", "present", "absent"),
        ("Bosch GSR 18V-55 с АКБ, ЗУ не входит", "present", "absent"),
        ("Bosch GSR 18V-55 с АКБ на 2,5 Ач и ЗУ", "present", "present"),
        ("Bosch GSR 18V-55 с АКБ, без АКБ, с ЗУ", "unknown", "present"),
        ("Bosch GSR 18V-55 с АКБ или ЗУ", "unknown", "unknown"),
        ("Bosch GSR 18V-55 без чехла для АКБ", "unknown", "unknown"),
        ("Bosch GSR 18V-55 с зарядным кабелем", "unknown", "unknown"),
        ("Bosch Soloist 18V", "unknown", "unknown"),
    ]
    for title, exp_bat, exp_chg in kit_matrix:
        got = extract_kit_state(title)
        assert got == {"battery": exp_bat, "charger": exp_chg}, (title, got, exp_bat, exp_chg)

    # Opposite mixed kit pairs must REJECT even with identical MPN
    for a_title, b_title in [
        ("Bosch GSR 18V-55 без АКБ и зарядного устройства", "Bosch GSR 18V-55 без АКБ с зарядным устройством"),
        ("Bosch GSR 18V-55 без аккумулятора и ЗУ", "Bosch GSR 18V-55 без аккумулятора с ЗУ"),
        ("Bosch GSR 18V-55 без АКБ и  ЗУ", "Bosch GSR 18V-55 без АКБ с ЗУ"),
        ("Bosch GSR 18V-55 с АКБ и ЗУ", "Bosch GSR 18V-55 с АКБ и ЗУ не входят в комплект"),
    ]:
        v, r = decide_sku_merge(SkuRecord("A", a_title, "M1"), SkuRecord("B", b_title, "M1"), 1.0)
        assert v == "REJECT", (a_title, b_title, v, r)

    # Ambiguous kit inside a single title must ABSTAIN even when MPN matches
    amb_v, amb_r = decide_sku_merge(
        SkuRecord("AMB1", "Bosch GSR 18V-55 Solo с 2 аккумуляторами", "M1"),
        SkuRecord("AMB2", "Bosch GSR 18V-55 Solo с 2 аккумуляторами", "M1"),
        1.0,
    )
    assert amb_v == "ABSTAIN" and amb_r == "ambiguous_kit", (amb_v, amb_r)

    # No transitive bridge via unknown kit or one-sided MPN
    v_ab, _ = decide_sku_merge(catalog[0], catalog[2], 0.90)
    v_bc, _ = decide_sku_merge(catalog[2], catalog[1], 0.90)
    v_ac, _ = decide_sku_merge(catalog[0], catalog[1], 0.90)
    assert v_ab == "ABSTAIN" and v_bc == "ABSTAIN" and v_ac == "REJECT", (v_ab, v_bc, v_ac)

    mpn_a = SkuRecord("A", "Bosch GSR 18V-55 без АКБ и ЗУ", "X")
    mpn_b = SkuRecord("B", "Bosch GSR 18V-55 без АКБ и ЗУ", "")
    mpn_c = SkuRecord("C", "Bosch GSR 18V-55 без АКБ и ЗУ", "Y")
    assert decide_sku_merge(mpn_a, mpn_b, 0.95)[0] == "ABSTAIN"
    assert decide_sku_merge(mpn_b, mpn_c, 0.95)[0] == "ABSTAIN"
    assert decide_sku_merge(mpn_a, mpn_c, 0.95)[0] == "REJECT"

    # Explicit direction conflict overrides same MPN; multi-output sets & DP alias
    assert decide_sku_merge(
        SkuRecord("D1", "переходник DisplayPort → HDMI", "M1"),
        SkuRecord("D2", "переходник HDMI → DisplayPort", "M1"),
        0.95,
    )[0] == "REJECT"
    assert decide_sku_merge(
        SkuRecord("H1", "переходник HDMI → VGA"),
        SkuRecord("H2", "переходник HDMI → VGA + DVI"),
        0.95,
    )[0] == "REJECT"
    assert decide_sku_merge(
        SkuRecord("U1", "хаб USB-C → HDMI + VGA"),
        SkuRecord("U2", "хаб USB-C → VGA + HDMI"),
        0.95,
    )[0] == "MERGE"
    assert decide_sku_merge(
        SkuRecord("DP1", "переходник DP → HDMI"),
        SkuRecord("DP2", "переходник DisplayPort → HDMI"),
        0.95,
    )[0] == "MERGE"
    assert decide_sku_merge(
        SkuRecord("K1", "Bosch GSR 18V-55 с АКБ и ЗУ"),
        SkuRecord("K2", "Bosch GSR 18V-55 с АКБ и ЗУ"),
        0.95,
    )[0] == "MERGE"
    assert decide_sku_merge(
        SkuRecord("Q", "переходник с DisplayPort на HDMI"), catalog[3], 0.92
    )[0] == "MERGE"
    assert decide_sku_merge(catalog[3], catalog[4], 0.92)[0] == "REJECT"
    assert decide_sku_merge(catalog[3], catalog[5], 0.92)[0] == "ABSTAIN"
    print("\n[OK] Транзитивные мосты, неоднозначности и граничные конфликты заблокированы; все проверки пройдены.")


if __name__ == "__main__":
    main()
