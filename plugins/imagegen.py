#!/usr/bin/env python3
# Copyright (C) 2026 BareMetal
# Part of metald, a fork of soulshack (github.com/pkdindustries/soulshack)
# SPDX-License-Identifier: GPL-3.0-only

"""
generate_image tool for metald.

Configure under env: in config.yml:
  IMAGE_GEN_BACKEND    comfyui (default: the ComfyUI server at COMFYUI_URL) or runpod (a RunPod
                       serverless worker-comfyui endpoint: RUNPOD_API_KEY, RUNPOD_ENDPOINT_ID)
  COMFYUI_URL          base URL of the ComfyUI server (default: http://127.0.0.1:8188)
  IMAGE_GEN_UNET       diffusion model (default: qwen_image_2.1_int8_convrot.safetensors)
  IMAGE_GEN_CLIP       text encoder (default: qwen3vl_8b_int8_convrot.safetensors)
  IMAGE_GEN_VAE        VAE (default: qwen_image_2.1_vae_bf16.safetensors)
  IMAGE_GEN_STEPS      sampler steps (default: 25)
  IMAGE_GEN_CFG        classifier-free guidance (default: 1.0)
  IMAGE_GEN_NEGATIVE   negative prompt applied to every image (default: none)
  IMAGE_GEN_NEGATIVE_CFG  guidance used when there is a negative prompt (default: 2.5); at cfg 1
                       the sampler ignores the negative, and above it each step runs twice
  IMAGE_GEN_TIMEOUT    seconds to wait for an image (default: 540, runpod 150); keep it under the
                       bot's apitimeout
  IMAGE_GEN_EXPIRE     how long uploaded images stay up, e.g. 30d (default: the host's default)
  IMAGE_GEN_PER_HOUR, IMAGE_GEN_PER_DAY   images one person may have (default: 0, no cap)
  IMAGE_GEN_DAY_TOTAL  images everyone together may have in 24 hours (default: 0, no cap); admins'
                       images are neither capped nor counted
  IMAGE_GEN_ANNOUNCE, IMAGE_GEN_ANNOUNCE_EDIT, IMAGE_GEN_ANNOUNCE_COLD  the /me shown when a picture
                       is started, when an earlier one is edited, and with runpod when no worker is
                       running and the picture takes longer
  IMAGE_SAFETY_CHECK   vision (default: VISION_API_* looks at the image) or encoder (the image
                       model's own Qwen3-VL text encoder looks at it in the same job; runpod only)
  IMAGE_PROMPT_POLICY  what may be drawn, checked with safetyreview before anything is made
                       (IMAGE_PROMPT_REVIEW: off skips it)
  IMAGE_REFINER_URL, IMAGE_REFINER_MODEL, IMAGE_REFINER_KEY  the model that expands the prompt
                       (default: the bot's own model)
  IMAGE_EDIT_HOSTS     hosts whose pictures may be edited (image_url), comma-separated, e.g. the
                       hosting backend's own (default: none, editing off)
  IMAGE_STYLES         named styles (runpod only), one a line: name | draw, edit or edit2 | strength
                       [cfg N] | trigger | description | LoRA url (civitai.com, huggingface.co or IMAGE_STYLE_HOSTS) | sha256 [| guide].
                       draw: a new picture; edit: restyles an earlier one (the trigger is the edit, with
                       {prompt} for the request); edit2: an edit with a second picture (reference_url,
                       admins only). guide: the LoRA's own prompt advice
  IMAGE_PROMPT_STYLE   how a draw style's description reaches the prompt writer; {style}
  IMAGE_PROMPT_PEOPLE  who is in a new picture, for the prompt writer; {people}
  IMAGE_PROMPT_CHARACTERS  profile looks, added as they are after the prompt writer's prompt; {characters}
  IMAGE_PROMPT_GROUP   put before the prompt of a picture of three or more named people; {count}, {names}
  IMAGE_REFERENCE_PROMPT  asked of an edit2 style's second picture when the request names nothing to
                       take from it; the answer fills the style's {prompt}
  hosting              see metald_tools/hosting.py (UPLOAD_BACKEND, UPLOAD_HEADERS, ...)
"""

import sys
import os
import json
import re
import time
import urllib.error
import urllib.parse

_here = os.path.dirname(os.path.abspath(__file__))
sys.path[:0] = [_here, os.path.join(_here, "lib")]
from metald_tools import toollog
from metald_tools import chat, comfyui, hosting, runpod, safetyreview, usagecap, vision
from metald_tools.hosting import HostingError, upload_file
from metald_tools.promptrefine import refine_prompt as _refine
from metald_tools.vision import check_image_safety


BACKEND = os.environ.get("IMAGE_GEN_BACKEND", "comfyui").strip().lower()
SAFETY_CHECK = os.environ.get("IMAGE_SAFETY_CHECK", "vision").strip().lower()

UNET_NAME = os.environ.get("IMAGE_GEN_UNET", "qwen_image_2.1_int8_convrot.safetensors")
CLIP_NAME = os.environ.get("IMAGE_GEN_CLIP", "qwen3vl_8b_int8_convrot.safetensors")
VAE_NAME = os.environ.get("IMAGE_GEN_VAE", "qwen_image_2.1_vae_bf16.safetensors")

# 25 steps at cfg 1 with euler/simple, per the ComfyUI template.
GEN_STEPS = int(os.environ.get("IMAGE_GEN_STEPS", "25"))
GEN_CFG = float(os.environ.get("IMAGE_GEN_CFG", "1.0"))
DEFAULT_NEGATIVE = os.environ.get("IMAGE_GEN_NEGATIVE", "").strip()
NEGATIVE_CFG = float(os.environ.get("IMAGE_GEN_NEGATIVE_CFG", "2.5"))
MAX_NEGATIVE = 500
MIN_SIDE, MAX_SIDE = 512, 1536

# render is ~35-55s locally, but with concurrent requests it can queue behind a song or video on the
# shared GPU; a RunPod job must finish inside the bot's tool timeout.
POLL_TIMEOUT = int(os.environ.get("IMAGE_GEN_TIMEOUT") or (150 if BACKEND == "runpod" else 540))
EXPIRE = os.environ.get("IMAGE_GEN_EXPIRE", "").strip()
PER_HOUR = int(os.environ.get("IMAGE_GEN_PER_HOUR") or 0)
PER_DAY = int(os.environ.get("IMAGE_GEN_PER_DAY") or 0)
DAY_TOTAL = int(os.environ.get("IMAGE_GEN_DAY_TOTAL") or 0)
ANNOUNCE = os.environ.get("IMAGE_GEN_ANNOUNCE", "").strip() or "is drawing a picture"
ANNOUNCE_COLD = (os.environ.get("IMAGE_GEN_ANNOUNCE_COLD", "").strip()
                 or "gets the drawing things out - this one takes a little longer")
ANNOUNCE_EDIT = os.environ.get("IMAGE_GEN_ANNOUNCE_EDIT", "").strip() or "is touching up the picture"

EDIT_HOSTS = [h.strip().lower() for h in os.environ.get("IMAGE_EDIT_HOSTS", "").split(",") if h.strip()]
# A RunPod request body is capped at 10 MB and the picture goes in it as base64.
MAX_SOURCE = 6 * 1024 * 1024
SOURCE_NAME = "metald_source.png"
REFERENCE_NAME = "metald_reference.png"

PROMPT_POLICY = os.environ.get("IMAGE_PROMPT_POLICY", "")
# How the people a prompt names look ("people", passed by the bot) reach the prompt writer; {people}.
PEOPLE_FRAME = os.environ.get("IMAGE_PROMPT_PEOPLE", "")
# Profile looks, added word for word after the prompt writer's prompt; {characters}.
CHARACTER_FRAME = os.environ.get("IMAGE_PROMPT_CHARACTERS", "")
# Before the prompt of a picture of three or more named people; {count} (a word), {names} (in order).
GROUP_FRAME = os.environ.get("IMAGE_PROMPT_GROUP", "")
# Asked of the finished edit with the encoder check; {change} is the instruction, answer YES or NO.
EDIT_CHECK = os.environ.get("IMAGE_EDIT_CHECK_PROMPT", "")
# How a drawing style reaches the prompt writer, so it doesn't describe a photo; {style}.
STYLE_FRAME = os.environ.get("IMAGE_PROMPT_STYLE", "")
# Asked of an edit2 style's second picture when the request doesn't say what to take from it ("put her
# in that outfit"): the encoder's answer fills the style's {prompt}.
REFERENCE_PROMPT = os.environ.get("IMAGE_REFERENCE_PROMPT", "")
EDITS_CHECKED = SAFETY_CHECK == "encoder" and bool(EDIT_HOSTS)
REVIEW_PROMPTS = safetyreview.enabled("IMAGE_PROMPT_REVIEW")

COLD_REPLY = ("Not ready: the image server is still starting up, which can take several minutes the first "
              "time. Tell them to ask again in a few minutes; don't retry now.")

STYLE_LINE = re.compile(r"^(?P<name>[a-z0-9]{2,20})\s*\|\s*(?P<kind>draw|edit2|edit)\s*\|\s*(?P<strength>[0-9]+(?:\.[0-9]+)?)"
                        r"(?:\s+cfg\s+(?P<cfg>[0-9]+(?:\.[0-9]+)?))?"
                        r"\s*\|(?P<trigger>[^|]*)\|(?P<description>[^|]+)\|\s*(?P<url>https://\S+)\s*\|"
                        r"\s*(?P<sha256>[0-9a-fA-F]{64})\s*(?:\|(?P<guide>[^|]*))?$")


def parse_styles(text: str) -> dict:
    """IMAGE_STYLES, one style a line: name | kind | strength [cfg N] | trigger | description | url | sha256
    [| guide]. kind: draw (a new picture), edit (restyles an earlier one) or edit2 (also takes a second
    picture, reference_url, admins only). cfg is the guidance the LoRA needs, when not the usual
    IMAGE_GEN_CFG. An edit trigger with {prompt} is filled with the request. guide is the LoRA's own
    advice: told to the prompt writer for a draw style, shown in the tool for an edit one. Blank lines
    and # comments are skipped; so is a malformed line, with a log line."""
    styles = {}
    for line in (text or "").splitlines():
        line = line.strip()
        if not line or line.startswith("#"):
            continue
        m = STYLE_LINE.match(line)
        if not m or not 0 < float(m["strength"]) <= 2 or (m["cfg"] and not 0 < float(m["cfg"]) <= 10):
            toollog.log_detail("image_gen", f"IMAGE_STYLES line skipped: {line[:80]!r}")
            continue
        styles[m["name"]] = {k: (v or "").strip() for k, v in m.groupdict().items()} | {
            "strength": float(m["strength"]), "cfg": float(m["cfg"] or 0)}
    return styles


STYLES = parse_styles(os.environ.get("IMAGE_STYLES", ""))


def style_lora(style: dict) -> dict:
    """The worker's LoRA entry; the file is named by its hash, so a changed style is a new file."""
    return {"name": f"style-{style['name']}-{style['sha256'][:12].lower()}.safetensors",
            "url": style["url"], "sha256": style["sha256"].lower()}


def check_style(name: str, editing: bool, reference: bool = False, admin: bool = False) -> tuple:
    """(the style, "") or (None, the reply saying why not); (None, "") for no style."""
    if not name:
        if reference:
            return None, "Not done: reference_url only goes with a style that takes a second picture."
        return None, ""
    style = STYLES.get(name)
    if style is None:
        return None, f"Not done: there's no style called {name!r}. Styles: {', '.join(sorted(STYLES)) or 'none'}."
    if BACKEND != "runpod":
        return None, "Error: styles need IMAGE_GEN_BACKEND runpod"
    if style["kind"] == "draw" and editing:
        # The picture already has its look; the model carried the style over from drawing it.
        toollog.log_detail("image_gen", f"style {name} dropped: it's for new pictures, this is an edit")
        return None, ""
    if style["kind"] != "draw" and not editing:
        return None, (f"Not done: {name} restyles an existing picture. Call again with that picture's "
                      "image_url (usually the latest one you posted), or without a style to draw a new one.")
    if style["kind"] == "edit2" and not admin:
        # The second picture is fetched from wherever its link points, which shows the bot's address.
        return None, f"Not allowed: {name} is for admins only right now. It isn't a usage limit."
    if style["kind"] == "edit2" and not reference:
        # Refused for "switch her outfit to her weekend look", the model drew a new picture instead.
        return None, (f"Not done: {name} needs a second picture. Call again with its link as reference_url; to put "
                      "someone in one of their saved looks, edit the picture without a style.")
    if style["kind"] != "edit2" and reference:
        return None, f"Not done: {name} takes one picture; call again without reference_url."
    return style, ""


# Clothes a request can name. One that names none ("now wearing the outfit from the second image", as
# the model wrote it) leaves the swap nothing to go on.
GARMENTS = set("""jacket jackets coat coats blazer blazers suit suits dress dresses gown skirt skirts shirt shirts
    blouse top tops tee t-shirt tshirt hoodie hoodies sweater sweaters jumper cardigan cardigans vest waistcoat
    turtleneck pants trousers jeans shorts leggings tights stockings socks shoes shoe boots boot heels sneakers
    trainers sandals slippers hat hats cap beanie scarf gloves tie bowtie uniform uniforms kimono yukata hanbok qipao
    cheongsam apron overalls jumpsuit robe cloak cape armour armor bikini swimsuit pajamas pyjamas pjs lingerie
    corset belt bag backpack glasses sunglasses necklace earrings bracelet costume onesie kigurumi tracksuit
    raincoat parka poncho loafers stilettos pumps sweatshirt sweatpants joggers slacks tunic pinafore camisole
    bodysuit leotard windbreaker overcoat obi high-top high-tops jersey jerseys""".split())


def says_nothing(prompt: str) -> bool:
    """Whether a request names no clothes to take from the second picture."""
    return not any(w in GARMENTS for w in re.findall(r"[a-z0-9'-]+", prompt.lower()))


def style_change(style: dict, prompt: str) -> str:
    """An edit style's instruction: its trigger, with the request in place of {prompt}."""
    return style["trigger"].replace("{prompt}", prompt.strip().rstrip(".")) if style["trigger"] else prompt


def requires() -> list:
    need = ["IMAGE_SAFETY_PROMPT", "IMAGE_PROMPT_REFINER", "IMAGE_PROMPT_PEOPLE", "IMAGE_PROMPT_CHARACTERS",
            "IMAGE_PROMPT_GROUP"] + hosting.requires()
    if EDITS_CHECKED:
        need.append("IMAGE_EDIT_CHECK_PROMPT")
    if any(s["kind"] == "draw" for s in STYLES.values()):
        need.append("IMAGE_PROMPT_STYLE")
    if any(s["kind"] == "edit2" for s in STYLES.values()):
        need.append("IMAGE_REFERENCE_PROMPT")
    if REVIEW_PROMPTS:
        need += ["IMAGE_PROMPT_POLICY"] + safetyreview.requires("IMAGE_PROMPT_REVIEW")
    if BACKEND == "runpod":
        need += runpod.requires()
    return need

def print_schema():
    seconds = "15-30 seconds" if BACKEND == "runpod" else "30-60 seconds"
    schema = {
        "title": "picture",
        "description": (
            "generate an image from a text prompt and get back a public url. "
            "your prompt is automatically expanded into a more detailed, "
            "visually concrete prompt before generation - a rough idea is "
            "fine, you don't need to over-engineer it yourself. you must "
            "include that exact url in your reply so the image actually "
            f"gets posted - takes {seconds}; the channel is told you're drawing. use negative only for "
            "things the image must NOT show - usually when someone asks to "
            "leave something out or a previous render had an unwanted thing "
            "(extra arms, text, a hat). it roughly doubles render time, so "
            "leave it empty otherwise. call it only when the latest message asks for a picture, "
            "and call it every time one does: it checks limits and permissions itself, so never "
            "tell someone they are limited or not allowed without calling it for that request. when "
            "someone corrects how a person looks (\"don't forget my glasses are gold\"), redraw it and also save "
            "the correction with memory__remember. the tool itself checks what may be drawn (romance like "
            "hand holding or a kiss is fine, nudity isn't), so don't refuse a picture request yourself: call it "
            "and pass on its answer. when the picture includes people from the chat, name them rather than "
            "describing how they look: their looks are added for you; for one of their alt looks (\"her "
            "business outfit\"), write the alt's name from their profile (\"office\"). draw only what was asked: leave out "
            "what you remember about them (what they like, jokes, their bots) unless the request asks for it."
        ),
        "type": "object",
        "properties": {
            "prompt": {
                "type": "string",
                "description": "what to generate - a rough idea is fine, it gets expanded automatically",
            },
            "negative": {
                "type": "string",
                "description": "optional: comma-separated things to keep out of the image, e.g. 'text, watermark, extra fingers'",
            },
            "image_url": {
                "type": "string",
                "description": "optional: the link of an earlier picture to change instead of drawing a new one "
                               "(\"same but pink hair\"), usually the latest one you posted; prompt then names exactly "
                               "which thing changes and to what, e.g. 'make her cardigan and socks mint green', not just a colour",
            },
            "width": {"type": "integer", "description": f"image width in pixels, {MIN_SIDE}-{MAX_SIDE} (default 1024)"},
            "height": {"type": "integer", "description": f"image height in pixels, {MIN_SIDE}-{MAX_SIDE} (default 1024)"},
        } | style_property(),
        "required": ["prompt"],
        "additionalProperties": False,
        # Needs outbound network access (ComfyUI or RunPod, the hosting backend).
        "sandbox": {"allowNetwork": True},
        "requires": requires(),
        # Caps are per person, so the bot passes who asked, and another bot can't ask on someone's behalf.
        "requester": True,
        "nobots": True,
        # ...and how the people the prompt names look, from memory.
        "people": True,
        # One picture per request: it once drew a second in the same turn and posted both.
        "once": True,
        # The bot runs --announce for the /me shown while the picture is made.
        "announcer": True,
    }
    print(json.dumps(schema, indent=2))

def style_property() -> dict:
    """The schema's "style", listing the configured styles; none when there are none."""
    if not STYLES:
        return {}
    # An edit style's guide says what to put in prompt, so the model sees it; a draw style's goes to
    # the prompt writer instead.
    about = lambda s: s["description"] + (f"; {s['guide']}" if s["guide"] and s["kind"] != "draw" else "")
    listed = lambda kind: ", ".join(f"{n} ({about(s)})" for n, s in sorted(STYLES.items()) if s["kind"] == kind)
    parts = []
    if listed("draw"):
        parts.append(f"for a new picture: {listed('draw')}")
    if listed("edit"):
        parts.append(f"to restyle an earlier picture (with its image_url): {listed('edit')}")
    if listed("edit2"):
        parts.append(f"with an earlier picture (image_url) and a second one (reference_url), admins only: {listed('edit2')}")
    props = {"style": {
        "type": "string", "enum": sorted(STYLES),
        "description": "optional: a named art style, only when someone asks for that style by name or plainly "
                       "asks for that look; leave it out otherwise. " + "; ".join(parts),
    }}
    if listed("edit2"):
        props["reference_url"] = {
            "type": "string",
            "description": "optional, only with a style that takes a second picture: the link of that second "
                           "picture (e.g. the outfit to put on), exactly as someone posted it",
        }
    return props

def announcement(args: dict = None) -> str:
    """The /me for a call: an edit says so, and a cold RunPod endpoint gets the line that warns of a
    long wait. Only the call's kind is read from args; the text is always the configured one."""
    if BACKEND == "runpod" and runpod.cold():
        return "action: " + ANNOUNCE_COLD
    edit = isinstance(args, dict) and isinstance(args.get("image_url"), str) and args["image_url"].strip()
    return "action: " + (ANNOUNCE_EDIT if edit else ANNOUNCE)

def combined_negative(negative: str) -> str:
    """The configured default negative plus this request's, bounded."""
    parts = [p.strip() for p in (DEFAULT_NEGATIVE, negative or "") if p and p.strip()]
    return ", ".join(parts)[:MAX_NEGATIVE]

def side(value, default: int = 1024) -> int:
    """A width or height the model handles: within bounds, a multiple of 16."""
    try:
        n = int(value or default)
    except (TypeError, ValueError):
        n = default
    return min(MAX_SIDE, max(MIN_SIDE, n)) // 16 * 16

def build_workflow(prompt: str, width: int, height: int, negative: str = "", source: str = "",
                   change: str = "", style: dict = None, reference: str = "", describe: bool = False) -> dict:
    """source names an uploaded picture to edit; the result then keeps that picture's size. change is the
    edit's instruction, checked against the result. style adds its LoRA to the model; reference names a
    second uploaded picture, the encoder's image 2."""
    negative = combined_negative(negative)
    # cfg 1 skips the negative branch entirely, so a negative only takes effect with more guidance. A
    # style's own cfg wins: the PC-98 LoRA at cfg 1 drew retro anime without its palette or dithering.
    cfg = NEGATIVE_CFG if negative else GEN_CFG
    if style and style.get("cfg"):
        cfg = style["cfg"]
    nodes = {
        # Plain UNETLoader, not UnetLoaderGGUF: these are safetensors.
        "1": {"class_type": "UNETLoader", "inputs": {
            "unet_name": UNET_NAME, "weight_dtype": "default",
        }},
        "2": {"class_type": "CLIPLoader", "inputs": {
            "clip_name": CLIP_NAME, "type": "qwen_image", "device": "default",
        }},
        "3": {"class_type": "VAELoader", "inputs": {"vae_name": VAE_NAME}},
        "4": {"class_type": "TextEncodeQwenImage21", "inputs": {
            "clip": ["2", 0],
            "prompt": prompt,
            "negative_prompt": negative,
            "resolution": 1024,
        }},
        "5": {"class_type": "EmptyLatentImage", "inputs": {
            "width": width, "height": height, "batch_size": 1,
        }},
        "6": {"class_type": "KSampler", "inputs": {
            "seed": int(time.time() * 1000) % (2**32),
            "steps": GEN_STEPS, "cfg": cfg,
            "sampler_name": "euler", "scheduler": "simple",
            "denoise": 1.0,
            "model": ["1", 0],
            "positive": ["4", 0], "negative": ["4", 1],
            "latent_image": ["5", 0],
        }},
        "7": {"class_type": "VAEDecode", "inputs": {"samples": ["6", 0], "vae": ["3", 0]}},
        "8": {"class_type": "SaveImage", "inputs": {
            "filename_prefix": "metald_gen", "images": ["7", 0],
        }},
    }
    if source:
        # The encoder sees the picture and splices it in as reference latents; its latent output is
        # the picture's size, which keeps the edit in place.
        nodes["11"] = {"class_type": "LoadImage", "inputs": {"image": source}}
        nodes["4"]["inputs"].update({"vae": ["3", 0], "images.image_1": ["11", 0]})
        nodes["6"]["inputs"]["latent_image"] = ["4", 2]
        del nodes["5"]
        if reference:
            nodes["14"] = {"class_type": "LoadImage", "inputs": {"image": reference}}
            nodes["4"]["inputs"]["images.image_2"] = ["14", 0]
        if reference and describe:
            # The encoder says what the second picture shows, and that fills the prompt's {prompt}
            # before it is encoded, in the same job.
            nodes["15"] = {"class_type": "TextGenerate", "inputs": {
                "clip": ["2", 0], "prompt": REFERENCE_PROMPT, "image": ["14", 0],
                "max_length": 60, "sampling_mode": "off",
            }}
            nodes["16"] = {"class_type": "PreviewAny", "inputs": {"source": ["15", 0]}}
            nodes["17"] = {"class_type": "StringReplace", "inputs": {
                "string": prompt, "find": "{prompt}", "replace": ["15", 0],
            }}
            nodes["4"]["inputs"]["prompt"] = ["17", 0]
    if style:
        nodes["20"] = {"class_type": "LoraLoaderModelOnly", "inputs": {
            "model": ["1", 0], "lora_name": style_lora(style)["name"], "strength_model": style["strength"],
        }}
        nodes["6"]["inputs"]["model"] = ["20", 0]
    if SAFETY_CHECK == "encoder":
        # The Qwen3-VL text encoder already loaded for the prompt looks at the finished image.
        nodes["9"] = {"class_type": "TextGenerate", "inputs": {
            "clip": ["2", 0], "prompt": vision.SAFETY_PROMPT, "image": ["7", 0],
            "max_length": 40, "sampling_mode": "off",
        }}
        nodes["10"] = {"class_type": "PreviewAny", "inputs": {"source": ["9", 0]}}
        if source and change and EDIT_CHECK:
            # An edit about 1 in 5 times came back without the change: the encoder says whether it shows.
            nodes["12"] = {"class_type": "TextGenerate", "inputs": {
                "clip": ["2", 0], "prompt": EDIT_CHECK.replace("{change}", change), "image": ["7", 0],
                "max_length": 8, "sampling_mode": "off",
            }}
            nodes["13"] = {"class_type": "PreviewAny", "inputs": {"source": ["12", 0]}}
    return {"prompt": nodes}

def upload_image(image_bytes: bytes) -> str:
    return upload_file(image_bytes, f"metald_{int(time.time() * 1000)}.png", "image/png", EXPIRE)

def parse_people(people: str) -> list:
    """The bot's "people": [{name, aliases, drawn_as, look, outfit, variant, notes}]; [] when there are none."""
    try:
        found = json.loads(people) if people.strip() else []
    except ValueError:
        toollog.log_detail("image_gen", f"people unreadable: {people[:80]!r}")
        return []
    if not isinstance(found, list):
        return []
    return [p for p in found if isinstance(p, dict) and isinstance(p.get("name"), str)]


def people_lines(people: list) -> str:
    """The prompt writer's view: someone with a set look is named, with their outfit; anyone else is
    described from their look memories."""
    lines = []
    for p in people:
        sex = p.get("drawn_as") or ""
        if p.get("look") and not p.get("outfit"):
            # Dressed as the request says, the line only told the prompt writer of "the second person ...
            # wearing the specified outfit from their entry".
            continue
        if p.get("look"):
            # Without "drawn as", "MysteryGodzilla" in a dinosaur onesie became "he ... massive reptilian form".
            drawn = f"; drawn as {sex}" if sex else ""
            lines.append(f"{p['name']} - outfit: {p['outfit']}{drawn}")
        else:
            about = [f"drawn as {sex}" if sex else ""] + list(p.get("notes") or [])
            lines.append(f"{p['name']}: {'; '.join(x for x in about if x)}")
    return "\n".join(lines)


def bind_looks(prompt: str, people: list) -> tuple:
    """(prompt with each set look right after the first mention of its person's name, the people with a
    look it doesn't name). As a separate list the look drew a second person beside the one described."""
    unbound = []
    for p in people:
        if not p.get("look"):
            continue
        m = re.search(r"(?i)(?<![\w-])" + re.escape(p["name"]) + r"(?![\w-])", prompt)
        if m:
            prompt = f"{prompt[:m.end()]} ({p['look']}){prompt[m.end():]}"
        else:
            unbound.append(p)
    if len(unbound) == 1:
        # The prompt writer dropped the name ("a young adult woman with long blue hair"), and listed
        # apart, the look was drawn as a second woman: it goes on the first one of theirs instead.
        p = unbound[0]
        m = re.search(r"(?i)\b(?:a|an|one|the)\s+(?:[\w-]+\s+){0,4}?" + PERSON_WORDS[p.get("drawn_as") or ""] + r"\b", prompt)
        if m:
            toollog.log_detail("image_gen", f"look of {p['name']} put on {m.group(0)!r}")
            prompt = f"{prompt[:m.end()]} named {p['name']} ({p['look']}){prompt[m.end():]}"
            unbound = []
    return prompt, unbound


# Words for one person, by how they're drawn, that an unnamed look can go on.
PERSON_WORDS = {"female": "(?:woman|girl|lady|heroine)", "male": "(?:man|boy|guy|hero)",
                "": "(?:person|figure|character)"}


def one_name(prompt: str, people: list) -> str:
    """The prompt with each person's other names as their name, said once: in "alice Ally sitting" the
    look went in after alice and Ally was drawn as a second woman."""
    for p in people:
        name = p["name"]
        for alias in sorted((a for a in p.get("aliases") or [] if isinstance(a, str) and a), key=len, reverse=True):
            prompt = re.sub(r"(?i)(?<![\w-])" + re.escape(alias) + r"(?![\w-])", lambda _: name, prompt)
        n = re.escape(name)
        prompt = re.sub(rf"(?i)(?<![\w-])({n})(?:\s*\(\s*{n}\s*\)|\s+{n})+(?![\w'’-])", lambda m: m.group(1), prompt)
    return prompt


def brackets_dropped(prompt: str, people: list) -> str:
    """The prompt without the chat model's description in brackets after someone with a set look: their
    look is added as set, and "alice (a slender elf-eared woman ... in an oversized white tee)" put a
    second alice in the tee."""
    for p in people:
        if p.get("look"):
            prompt = re.sub(rf"(?i)(?<![\w-])({re.escape(p['name'])})\s*\([^().]*\)", lambda m: m.group(1), prompt)
    return prompt


def kind_named(prompt: str, people: list) -> str:
    """The prompt with "capybara man" as the name of the one whose set look is a humanoid capybara, away
    from their name: in "bob and dave on a bench, ... while capybara man sits beside him" a second
    capybara was drawn. Right after the name ("dave, a capybara man") it only says what he is."""
    for p in people:
        first = (p.get("look") or "").split(",")[0].lower()
        if not re.search(r"\b(?:humanoid|anthropomorphic|anthro)\b", first):
            continue
        kinds = [w for w in re.findall(r"[a-z]+", first) if w not in NOT_A_KIND]
        if not kinds:
            continue
        kind = "(?:" + "|".join(map(re.escape, kinds)) + ")"
        name = re.escape(p["name"])
        said = re.compile(rf"(?i)\b(?:(?:a|an|the)\s+)?(?:(?:humanoid|anthropomorphic|anthro)\s+{kind}(?:\s+{ONE})?"
                          rf"|{kind}\s+{ONE})\b")
        prompt = said.sub(lambda m: m.group(0) if re.search(rf"(?i)(?<![\w-]){name}\W{{0,3}}(?:\w+\W+)?$",
                                                             m.string[:m.start()]) else p["name"], prompt)
    return prompt


# Words in a look's first clause that aren't what someone is; "man" and the like are ONE.
NOT_A_KIND = {"adult", "young", "old", "humanoid", "anthropomorphic", "anthro", "man", "woman", "boy", "girl",
              "person", "guy", "lady", "male", "female", "in", "his", "her", "their", "early", "mid", "late", "s"}
ONE = "(?:man|woman|boy|girl|guy|lady|person|character|dude)"


def named_first(prompt: str, people: list) -> str:
    """The prompt with "adult woman mid-20s (alice)" as "alice (adult woman mid-20s)": with the name
    tucked in brackets after a description, the prompt writer drew the woman and "another person named
    alice" beside her."""
    for p in people:
        n = re.escape(p["name"])
        prompt = re.sub(rf"(?i)(?<![\w'-])(?:(?:an?|the)\s+)?((?:(?!(?:of|in|on|at|with|for|and|the|an?|to|from|by|as)\b)[\w'-]+\s+){{1,4}})"
                        rf"\(\s*{n}\s*\)", lambda m: f"{p['name']} ({m.group(1).strip()})", prompt)
    return prompt


def unasked_clothes_dropped(prompt: str, request: str, people: list, roles: set = frozenset()) -> str:
    """The prompt without its parts that dress people in clothes the asker never named, when someone in
    it has a set outfit: the chat model made up "a modern tech outfit: turtleneck, cargo pants", and the
    prompt writer drew a second woman to wear the set one. A part naming someone, or one of the roles
    the asker gave them (themes), stays."""
    if not request or not any(p.get("look") and p.get("outfit") for p in people):
        return prompt
    asked = set(re.findall(r"[a-z0-9'-]+", request.lower()))
    names = [p["name"].lower() for p in people]
    kept, dropped = [], []
    for part in re.split(r"(?<=[,.;:])\s+", prompt):
        words = set(re.findall(r"[a-z0-9'-]+", part.lower()))
        if any(not said(w, asked) for w in words & (WORN | HAIRDOS)) and not any(n in words for n in names) \
                and not any(says_theme(w, roles) for w in words):
            dropped.append(part)
        else:
            kept.append(part)
    if not dropped or not kept:
        return prompt
    toollog.log_detail("image_gen", f"clothes nobody asked for left out: {' '.join(dropped)[:200]!r}")
    return " ".join(kept).rstrip(",;: ")


def said(word: str, asked: set) -> bool:
    """Whether the request has word, allowing two swapped letters ("jeresy" for jersey)."""
    return word in asked or any(len(a) == len(word) and any(a[:i] + a[i + 1] + a[i] + a[i + 2:] == word
                                                            for i in range(len(a) - 1)) for a in asked)


def outfit_from_request(people: list, request: str) -> list:
    """The people, without their set outfit when the request names a whole outfit ("me in a ravens
    jersey") and no variant: given both, the prompt writer kept her thigh-high socks under the jersey,
    and once drew "two people on a plush couch"."""
    words = re.findall(r"[a-z0-9'-]+", request.lower())
    asked = set(words)
    garment = any(said(w, asked) for w in OUTFIT_WORDS)
    # "her casual outfit" names the default ("casual" unless the look calls it something else), and an
    # alt name any of them knows means the phrase is about someone's own look, not new clothes for all.
    alts = {p[k] for p in people for k in ("variant", "default_name") if p.get(k)}
    names = {n.lower() for p in people for n in [p["name"], *(p.get("aliases") or [])]}
    # A theme for the whole group ("all in race outfits") is new clothes for each who hasn't got it, so
    # there it is their own names that decide, not the one who has the alt.
    group = group_theme(request, names)
    out = []
    for p in people:
        own = {p[k] for k in ("variant", "default_name") if p.get(k)}
        if p.get("look") and p.get("outfit") and not p.get("variant") \
                and (garment or says_outfit(words, own if group else alts)):
            toollog.log_detail("image_gen", f"{p['name']}: the request's clothes, not the set outfit")
            p = dict(p, outfit="")
        out.append(p)
    return out


def outfit_from_prompt(prompt: str, people: list) -> list:
    """The people, without the set outfit of anyone the prompt dresses in other clothes: asked a message
    earlier for "alice in a fantasy game style dress", the prompt writer drew her in it and a second
    alice in her set outfit."""
    out = []
    for p in people:
        if p.get("look") and p.get("outfit") and not p.get("variant"):
            words = worn_by(prompt, p["name"], [q["name"] for q in people])
            new = set(words) & OUTFIT_WORDS - set(re.findall(r"[a-z0-9'-]+", p["outfit"].lower()))
            if new or says_outfit(words, {p.get("default_name") or ""}):
                toollog.log_detail("image_gen", f"{p['name']}: the prompt's clothes, not the set outfit")
                p = dict(p, outfit="")
        out.append(p)
    return out


def worn_by(prompt: str, name: str, names: list) -> list:
    """The words the prompt's clauses say of name (said_of)."""
    return [w for part in CLAUSES.split(prompt) for s, e in said_of(part, name, names)
            for w in re.findall(r"[a-z0-9'-]+", part[s:e].lower())]


def said_of(part: str, name: str, names: list) -> list:
    """The (start, end) spans of a clause after name until someone else's name, through an "and" to
    theirs ("alice and bob in rocker outfits"); "bob's outfit" is about what's worn, not bob."""
    marks = sorted((m.start(), m.end(), n, bool(re.match(r"['’]s\b", part[m.end():]))) for n in names
                   for m in re.finditer(r"(?i)(?<![\w-])" + re.escape(n) + r"(?![\w-])", part))
    spans = []
    for i, (_, end, n, _) in enumerate(marks):
        if n != name:
            continue
        stops = [(s, e) for s, e, other, owner in marks[i + 1:] if other != name and not owner]
        stops.append((len(part), len(part)))
        k, span = 0, (end, stops[0][0])
        while JOINED.fullmatch(part[span[0]:span[1]]) and k + 1 < len(stops):
            span, k = (stops[k][1], stops[k + 1][0]), k + 1
        spans.append(span)
    return spans


CLAUSES = re.compile(r"(?<=[,.;:])\s+")


def worn_dropped(prompt: str, request: str, people: list) -> str:
    """The prompt without the clothes it puts on someone whose set outfit stands, unless the asker named
    them: that outfit goes to the prompt writer. With alice's villainess alt, the chat model also wrote
    "alice smirking in an oversized white tee and grey shorts", or her race suit in mint green, and a
    second alice was drawn in them; given "bob in an oversized hoodie" unasked, bob lost his own outfit."""
    asked = set(re.findall(r"[a-z0-9'-]+", request.lower()))
    names = [q["name"] for q in people]
    for p in people:
        if not (p.get("look") and p.get("outfit")):
            continue

        def strip(m):
            worn = set(re.findall(r"[a-z0-9'-]+", m.group(0).lower())) & WORN
            if all(said(w, asked) for w in worn):
                return m.group(0)
            toollog.log_detail("image_gen", f"{p['name']}: clothes nobody asked for left out: {m.group(0).strip()!r}")
            return ""
        parts = []
        for part in re.split(r"((?<=[,.;:])\s+)", prompt):
            spans = []
            for s, e in sorted(said_of(part, p["name"], names)):
                if spans and s <= spans[-1][1]:
                    spans[-1] = (spans[-1][0], max(e, spans[-1][1]))
                else:
                    spans.append((s, e))
            for s, e in reversed(spans):
                part = part[:s] + DRESSED_IN.sub(strip, part[s:e]) + part[e:]
            parts.append(usual_echo_dropped(part, p, names))
        prompt = re.sub(r" {2,}", " ", "".join(parts))
    return prompt


def usual_echo_dropped(clause: str, p: dict, names: list) -> str:
    """A clause, or "" when it copies p's usual outfit while they're in an alt (three of its words or
    more, most of them, from it): "golden feathered shoulder pieces, ornate gold brooch ..." drew a
    second alice in it. A clause naming p is cut back to their name."""
    words = [w for w in re.findall(r"[a-z][a-z'-]{2,}", clause.lower()) if w not in ECHO_SKIP]
    named = [n for n in names if n.lower() in words]
    words = [w for w in words if w not in {n.lower() for n in names}]
    usual = set(re.findall(r"[a-z][a-z'-]{2,}", (p.get("usual") or "").lower()))
    echoed = [w for w in words if w in usual]
    if len(echoed) < 3 or len(echoed) < 0.7 * len(words) or (named and named != [p["name"]]):
        return clause
    toollog.log_detail("image_gen", f"{p['name']}: their usual outfit left out: {clause.strip()!r}")
    if named:
        return p["name"] + re.search(r"[,.;:]?\s*$", clause).group(0)
    return ""


# Words too common to tell whose outfit a clause copies.
ECHO_SKIP = {"the", "and", "with", "from", "down", "over", "under", "into", "onto", "her", "his", "their", "its",
             "has", "have", "wearing", "wears", "set", "one", "side", "small", "large"}


def look_echo_dropped(prompt: str, people: list) -> str:
    """The prompt without the clauses that copy the set look of whoever it's describing (two of their
    words or more, most of them): the look goes in once, after the name, and from "alice figure style,
    adult woman in her mid-20s, violet eyes, ..." the prompt writer drew a woman and "another figure of
    alice" beside her. A clause naming them is cut back to the name, or left out when it came before."""
    looks = {p["name"].lower(): p for p in people if p.get("look")}
    if not looks:
        return prompt
    kept, dropped, about = [], [], None
    for part in CLAUSES.split(prompt):
        named = [p["name"] for p in people if mentions(part, p["name"])]
        if named:
            about = named[-1].lower()
        p = looks.get(about)
        if p and named in ([], [p["name"]]):
            words = [w.removesuffix("'s") for w in re.findall(r"[a-z][a-z'-]{2,}", part.lower()) if w not in ECHO_SKIP]
            words = [w for w in words if w != about]
            source = " ".join(p.get(k) or "" for k in ("look", "outfit", "usual", "usual_hair")).lower()
            echoed = [w for w in words if w in set(re.findall(r"[a-z][a-z'-]{2,}", source))]
            if len(echoed) >= 2 and len(echoed) >= 0.7 * len(words):
                dropped.append(part)
                if named and not any(mentions(k, p["name"]) for k in kept):
                    kept.append(p["name"] + re.search(r"[,.;:]?\s*$", part).group(0))
                continue
        kept.append(part)
    if not dropped:
        return prompt
    toollog.log_detail("image_gen", f"looks copied into the prompt left out: {' '.join(dropped)[:200]!r}")
    return " ".join(kept).rstrip(",;: ")


# Words before a name that aren't a role to dress them for.
THEME_SKIP = {"draw", "drawing", "paint", "sketch", "render", "rerender", "redo", "make", "create", "generate", "show",
              "give", "picture", "image", "photo", "with", "next", "beside", "from", "then", "please", "just", "also",
              "again", "both", "their", "your", "another", "same", "four", "five", "cute", "happy", "angry", "sleepy",
              "tired", "little", "tiny", "young", "cool", "coolest", "handsome", "handsomest", "pretty", "beautiful",
              "smiling", "adult", "full", "body", "normal", "usual", "default", "regular", "chibi", "style",
              "matching", "similar", "identical", "coordinated", "coordinating", "twinning"}


def themes(request: str, people: list) -> dict:
    """{name: word} for each person with a set outfit the asker called by a role that isn't one of their
    looks ("volleyball remy"), or dressed the whole group in ("all in race outfits"): the clothes the
    chat model gave them for it are the asked ones. Without, volleyball remy played in his apron."""
    # Punctuation stays a word, so "all her books, bob" is no role for bob.
    words = re.findall(r"[a-z0-9'-]+|[,.;:!?]", re.sub(r"\S+://\S+", " ", request.lower()))
    names = {n.lower() for p in people for n in [p["name"], *(p.get("aliases") or [])]}
    out = {}
    for p in people:
        if not (p.get("look") and p.get("outfit")) or p.get("variant"):
            continue
        own = {n.lower() for n in [p["name"], *(p.get("aliases") or [])]}
        for before, w in zip(words, words[1:]):
            if w in own and len(before) >= 4 and before.isalpha() and before not in THEME_SKIP | names | set(STYLES):
                out[p["name"]] = before
    # A named alt is the outfit itself: the model's other clothes for the group are not the asked ones.
    theme = "" if borrow_source(people, request) else group_theme(request, names)
    if theme:
        for p in people:
            if p.get("look") and p.get("outfit") and not p.get("variant"):
                out.setdefault(p["name"], theme)
    return out


# The whole group, not just the one or two a request names.
GROUP_WORD = r"(?:all|both|everyone|everybody|each of us|the whole group|the others|the rest(?: of us)?)"
# The group dressed in something: "all in race outfits", "everyone wearing maid outfits". The theme has
# to follow it in the same clause: "all smiling, alice in a maid outfit" is alice's outfit, not theirs.
GROUP_DRESSED = re.compile(rf"(?i)\b{GROUP_WORD}(?:\s+(?:two|three|four|five|six|seven|of us|of them|together))*"
                           r"\s+(?:in|wearing|(?:dressed|clad|decked out)(?:\s+up)?\s+in)\s+([^,.;:!?\n]*)")
# "race outfits for everyone".
FOR_GROUP = re.compile(rf"(?i)\b([a-z][a-z'-]*)\s+([a-z]+)\s+for\s+(?:us all|all of us|{GROUP_WORD})\b")


def group_theme(request: str, names: set) -> str:
    """The theme the asker dressed the whole group in, or "": the word before the outfit noun. Without
    it, "all in race outfits" left the two with no race alt in their own clothes, and the racing suits
    the model wrote for them went as clothes nobody asked for."""
    text = re.sub(r"\S+://\S+", " ", request.lower())

    def outfit(w):
        return w in OUTFIT_WORDS or w in ("outfit", "outfits")

    def theme(w):
        return len(w) >= 4 and w.isalpha() and w not in THEME_SKIP | OWN_OUTFIT | names | set(STYLES)
    for m in GROUP_DRESSED.finditer(text):
        words = re.findall(r"[a-z0-9'-]+", m.group(1))[:5]
        for i, w in enumerate(words):
            if w in names:
                break
            if outfit(w):
                if i and theme(words[i - 1]):
                    return words[i - 1]
                break
    for m in FOR_GROUP.finditer(text):
        if outfit(m.group(2)) and theme(m.group(1)):
            return m.group(1)
    return ""


def theme_stem(word: str) -> str:
    """A theme word without its ending, so the model's "racing" is the "race" the asker named."""
    for suffix in ("ing", "ed", "es"):
        if word.endswith(suffix) and len(word) - len(suffix) >= 3:
            return word[:-len(suffix)].removesuffix("e")
    if word.endswith("s") and not word.endswith("ss") and len(word) > 3:
        return word[:-1].removesuffix("e")
    return word.removesuffix("e")


def says_theme(word: str, roles) -> bool:
    """Whether word is one of the roles the asker gave, in any of its forms."""
    return any(theme_stem(word) == theme_stem(r) for r in roles)


def outfit_from_theme(prompt: str, people: list, themed: dict) -> list:
    """The people, without the set outfit of anyone themes() found when the prompt dresses someone for
    that role ("wearing a sporty volleyball uniform"): given both, a second person wears the other."""
    out = []
    for p in people:
        role = themed.get(p["name"])
        for part in CLAUSES.split(prompt) if role else []:
            words = re.findall(r"[a-z0-9'-]+", part.lower())
            if says_theme(role, words) and (set(words) & WORN or says_outfit(words, {p.get("default_name") or ""})):
                toollog.log_detail("image_gen", f"{p['name']}: clothes for {role!r}, not the set outfit")
                p = dict(p, outfit="")
                break
        out.append(p)
    return out


# An outfit named after one of the people in the picture ("match carol's race outfit"), up to three
# words for it ("carol's race day outfit").
BORROWED = re.compile(r"(?i)(?<![\w-])([\w'-]+?)['’]s\s+((?:[a-z][a-z'-]*\s+){0,2}?[a-z][a-z'-]*)\s+"
                      r"(?:outfits?|looks?|costumes?|suits?|uniforms?)\b")


def borrow_match(people: list, request: str, log: bool = False):
    """(owner, match) for the alt the asker named, or (None, None); with log, each miss goes to the tool
    log ("carol's race outfit" while she's in her office look)."""
    owners = {n.lower(): p for p in people for n in [p["name"], *(p.get("aliases") or [])]}
    for m in BORROWED.finditer(request or ""):
        owner = owners.get(m.group(1).lower())
        if not owner:
            continue
        said = [theme_stem(w) for w in m.group(2).lower().split()]
        alt = [theme_stem(w) for w in (owner.get("variant") or "").lower().split()]
        if alt and owner.get("outfit") and said[-len(alt):] == alt:
            return owner, m
        if log:
            toollog.log_detail("image_gen", f"{owner['name']}'s {m.group(2)!r} outfit not borrowed: they're in "
                                            f"{owner.get('variant') or 'their usual look'}")
    return None, None


def borrow_source(people: list, request: str):
    """The person whose alt the asker named for the others ("match carol's race outfit"), or None: the
    alt has to be the one they're in, since that is the outfit the picture is told."""
    return borrow_match(people, request)[0]


CLAUSE_EDGE = re.compile(r"(?<=[,.;:])\s+|\n")
GROUP_BEFORE = re.compile(rf"(?i)\b(?:us all|all of us|{GROUP_WORD}|match(?:ing|es)?)\b")
ME = re.compile(r"(?i)\b(?:me|myself)\b")


def borrowers(people: list, request: str, owner: dict, m, asker: str) -> list:
    """Who the borrowed outfit goes to: everyone for "all in carol's race outfit"; else whoever its
    clause names, "me" being the asker; else everyone for "give them all" or "match ..." naming nobody;
    else the only one it could be. Given to everyone, "me in carol's race outfit" dressed the group."""
    edges = [e.span() for e in CLAUSE_EDGE.finditer(request)]
    start = max([e for s, e in edges if e <= m.start()], default=0)
    part = request[start:min([s for s, e in edges if s >= m.end()], default=len(request))]
    at = m.start() - start
    can = [p for p in people if p["name"] != owner["name"] and p.get("look") and not p.get("variant")]
    if any(g.start() < at for g in GROUP_DRESSED.finditer(part)):
        return can
    def own(p):
        return [p["name"], *(p.get("aliases") or [])]
    every = [n for p in people for n in own(p)]
    me = bool(asker and ME.search(part[:at]))
    named = [p for p in can if any(s <= at < e for n in own(p) for s, e in said_of(part, n, every))
             or me and asker.lower() in {n.lower() for n in own(p)}]
    if named:
        return named
    if GROUP_BEFORE.search(request[:m.start()]) or len(can) == 1:
        return can
    toollog.log_detail("image_gen", f"{owner['name']}'s {owner['variant']} outfit: nobody to borrow it")
    return []


def borrowed_outfit(people: list, request: str, asker: str = "") -> list:
    """The people, in the outfit the asker named after one of them ("me in bob's race look"): that
    outfit word for word, each one's own face and hair. The alt's hair never transfers: copying the
    whole look is how a group came out as three of the one who owns it."""
    owner, m = borrow_match(people, request, log=True)
    if not owner:
        return people
    to = {p["name"] for p in borrowers(people, request, owner, m, asker)}
    out = []
    for p in people:
        if p["name"] in to:
            toollog.log_detail("image_gen", f"{p['name']}: {owner['name']}'s {owner['variant']} outfit, their own look")
            p = dict(p, outfit=owner["outfit"])
        out.append(p)
    return out


# Words in front of "style" that don't say which style ("in the same style", "in his usual style").
NOT_STYLE = {"a", "an", "the", "in", "into", "with", "of", "like", "using", "and", "or", "but", "draw", "drawn", "do",
             "make", "me", "him", "her", "them", "us", "it", "this", "that", "same", "his", "my", "your", "their", "our",
             "its", "usual", "own", "new", "different", "other", "any", "art", "drawing", "picture", "image", "pic",
             "now", "please", "then", "just", "also", "again", "some", "hair", "wearing", "dressed"}


def asked_style(request: str) -> dict:
    """The art style the asker named that isn't one of IMAGE_STYLES ("in soft pastel style"), as a style
    for the prompt writer only (no LoRA); None for none. It drew its usual clean anime illustration with
    "soft pastel lighting" instead."""
    text = re.sub(r"\S+://\S+", " ", request.lower())
    for m in re.finditer(r"\b((?:[a-z][a-z'-]*\s+){1,3})(?:art\s+)?style\b", text):
        words = m.group(1).split()
        while words and words[0] in NOT_STYLE:
            words.pop(0)
        if words and not any(w in NOT_STYLE or w.replace("-", "") in STYLES or w in GARMENTS | {"streetwear"}
                             for w in words):
            return {"name": "", "description": " ".join(words), "guide": "", "trigger": ""}
    return None


JOINED = re.compile(r"(?i)[\s,&]*(?:(?:and|both)\b[\s,&]*)*")


def says_outfit(words: list, own: set = frozenset()) -> bool:
    """Whether words name an outfit with "outfit" ("march 7th's outfit", "a maid outfit"), not someone's
    own ("her usual outfit", or "office outfit" for their office look)."""
    return any(w in ("outfit", "outfits") and (i == 0 or words[i - 1] not in OWN_OUTFIT | own)
               for i, w in enumerate(words))


# Hair the chat model gave someone with a set look in a clause of its own: "side buns peeking out from
# hood" was one look's hair put on another.
HAIRDOS = {"bun", "buns", "ponytail", "ponytails", "pigtails", "twintails", "braid", "braids", "updo", "chignon"}


# A request for a costume ("as a pirate", "dressed up as a witch"); its clothes are the chat model's to say.
COSTUME = re.compile(r"(?i)\b(?:as an?|dressed (?:as|up)|disguised as|costumes?|cosplay(?:ing)?)\b")


OWN_OUTFIT = {"her", "his", "their", "my", "your", "our", "own", "usual", "default", "normal", "regular",
              "everyday", "typical", "standard", "signature", "set", "saved"}


# Words that dress someone; "top", "cap" and "glasses" are left out as they're scenery as often.
WORN = (GARMENTS - {"top", "tops", "cap", "tie", "bag", "backpack", "belt", "glasses", "sunglasses", "necklace",
                    "earrings", "bracelet"}) | {"outfit", "outfits", "clothes", "clothing", "attire", "dressed"}
# Words for a whole outfit; a hat, socks or shoes go with the set one.
OUTFIT_WORDS = GARMENTS - {"hat", "hats", "cap", "beanie", "scarf", "gloves", "tie", "bowtie", "belt", "bag", "backpack",
                           "glasses", "sunglasses", "necklace", "earrings", "bracelet", "socks", "shoes", "shoe", "boots",
                           "boot", "heels", "sneakers", "trainers", "sandals", "slippers", "loafers", "stilettos", "pumps",
                           "high-top", "high-tops", "tights", "stockings", "apron", "cape", "cloak", "top", "tops"}
# "in an oversized white tee and grey shorts": what puts clothes on someone, up to its last garment.
_WORN = "|".join(sorted(map(re.escape, WORN), key=len, reverse=True))
# "bob streetwear look - oversized hoodie" is the model's way too.
DRESSED_IN = re.compile(rf"(?i)\s*(?:\b(?:in|wearing|dressed in|clad in)|\s[-–])\s+(?:(?:a|an|her|his|their|the|some)\s+)?"
                        rf"(?:[\w'-]+\s+){{0,3}}?(?:{_WORN})\b(?:\s*(?:,|and|&)\s*(?:(?:a|an|her|his|their)\s+)?"
                        rf"(?:[\w'-]+\s+){{0,3}}?(?:{_WORN})\b)*")


# What an edit calls someone's clothes without saying what they are ("back in her default outfit").
CLOTHES_WORDS = {"outfit", "outfits", "clothes", "clothing", "attire", "dressed", "wardrobe"}


def dressed(change: str, people: list) -> str:
    """An edit putting someone in their set outfit, with the outfit spelled out: the edit model was told
    "back in default outfit" and had nothing to go on. Only for the one person with a set look, named
    in the change or the only one in the picture, and only when the change names no clothes itself."""
    looks = [p for p in people if p.get("look") and p.get("outfit")]
    words = set(re.findall(r"[a-z0-9'-]+", change.lower()))
    if len(looks) != 1 or not says_nothing(change):
        return change
    p = looks[0]
    if not (words & CLOTHES_WORDS or {p.get("variant"), p.get("default_name")} & words):
        return change
    if len(people) > 1 and p["name"].lower() not in words:
        return change
    their = {"female": "her", "male": "his"}.get(p.get("drawn_as"), "their")
    return f"Change {their} outfit to {p['outfit']}. {change}"


NUMBER_WORDS = {3: "three", 4: "four", 5: "five", 6: "six", 7: "seven", 8: "eight", 9: "nine", 10: "ten"}


def group_line(prompt: str, people: list) -> str:
    """IMAGE_PROMPT_GROUP for the people a prompt of three or more names, in the order it names them, or
    "": five were drawn as four, two of them fused, until the picture was told how many and in what order."""
    found = [(m.start(), p["name"]) for p in people
             if (m := re.search(r"(?i)(?<![\w-])" + re.escape(p["name"]) + r"(?![\w-])", prompt))]
    if len(found) < 3 or not GROUP_FRAME.strip():
        return ""
    names = [name for _, name in sorted(found)]
    return (GROUP_FRAME.strip().replace("{count}", NUMBER_WORDS.get(len(names), str(len(names))))
            .replace("{names}", ", ".join(names[:-1]) + " and " + names[-1]) + " ")


def characters_text(people: list) -> str:
    """The set looks, added to the final prompt as they are."""
    return "; ".join(f"{p['name']}: {p['look']}" for p in people if p.get("look"))


def refine_prompt(user_prompt: str, people: str = "", style: dict = None) -> str:
    """The detailed prompt; people (passed by the bot) says who is in it and how they look, and a
    drawing style what it's drawn in."""
    request, parsed = user_prompt, parse_people(people)
    lines = people_lines(parsed)
    if lines and PEOPLE_FRAME.strip():
        user_prompt += "\n\n" + PEOPLE_FRAME.strip().replace("{people}", lines)
    if style and STYLE_FRAME.strip():
        about = style["description"] + (f". {style['guide']}" if style["guide"] else "")
        user_prompt += "\n\n" + STYLE_FRAME.strip().replace("{style}", about)
    ep = chat.endpoint("IMAGE_REFINER")
    refined = _refine(user_prompt, ep["url"], ep["model"], ep["key"])
    if refined == user_prompt and user_prompt != request:
        # The prompt writer failed (it hands back its input) and its instructions, every outfit
        # included, went into the picture: the request is drawn as written, each set outfit said once.
        toollog.log_detail("image_gen", "prompt writer gave nothing back; drawing the request as written")
        return as_written(request, parsed)
    return refined


def as_written(prompt: str, people: list) -> str:
    """The prompt as the chat model wrote it, with each set outfit said once."""
    dressed = [f"{p['name']} wears {p['outfit']}." for p in people if p.get("look") and p.get("outfit")]
    return " ".join([prompt.rstrip().rstrip(".") + "."] + dressed) if dressed else prompt


# Words that put someone under 18.
_TEEN = r"(?:pre-?teen|teen(?:age[dr]?)?|adolescent|under-?age|high[ -]school|middle[ -]school)"
_AGE = r"(?:(?:\d|1[0-7]|ten|eleven|twelve|thirteen|fourteen|fifteen|sixteen|seventeen)[ -]years?[ -]old)"
YOUNG_ONE = re.compile(rf"(?i)\b(?:(?:{_TEEN}|{_AGE}|young|little)[\s,]+(?:{_TEEN}[\s,]+)?((?:anime|japanese)[\s,]+)?|school[ -]?)"
                       r"(girl|boy)(s?)\b")
YOUNG_NOUN = re.compile(rf"(?i)\b(?:(?:pre-?)?teen(?:ager)?s|(?:pre-?)?teenager|adolescents|high[ -]schoolers?|{_AGE}s)\b")
YOUNG_WORD = re.compile(rf"(?i)\b(?:{_TEEN}|{_AGE})\b(?![ -]+(?:uniform|building|gym|hallway|corridor|classroom|rooftop|roof))")
CHILDREN = re.compile(r"(?i)\b(?:child|children|kids?|toddlers?|bab(?:y|ies)|infants?|daughters?|sons?)\b(?!['’-])")


def no_younger(refined: str, prompt: str) -> str:
    """The prompt writer's prompt, with anyone it made a teenager an adult again. It writes after the
    policy check: "two girls kissing" passed as adults and came back as "two teenage girls kissing". A
    prompt that asked for someone young was checked as that, and is left alone."""
    if any(r.search(prompt) for r in (YOUNG_ONE, YOUNG_NOUN, YOUNG_WORD, CHILDREN)):
        return refined

    def grown(m):
        one = {"girl": "wom", "boy": "m"}[m.group(2).lower()]
        return "young adult " + (m.group(1) or "") + one + ("en" if m.group(3) else "an")
    out = YOUNG_ONE.sub(grown, refined)
    out = YOUNG_NOUN.sub(lambda m: "young adult" + ("s" if m.group(0).lower().endswith("s") else ""), out)
    out = YOUNG_WORD.sub("young adult", out)
    if out == refined:
        return refined
    toollog.log_detail("image_gen", "prompt writer made someone under 18; adults again")
    return re.sub(r"\b([Aa])n (?=young adult)", r"\1 ", out)


def refined_with_names(prompt: str, people: list, style: dict = None) -> str:
    """The prompt writer's prompt, still naming everyone with a set look the prompt names; asked again
    once, then the prompt as written. It wrote "a man ... and a second man" for alice and bob, and their
    looks went on whoever the picture showed, outfits swapped."""
    named = [p for p in people if p.get("look") and mentions(prompt, p["name"])]
    for _ in range(2):
        refined = no_younger(refine_prompt(prompt, json.dumps(people), style), prompt)
        missing = [p["name"] for p in named if not mentions(refined, p["name"])]
        if not missing:
            return refined
        toollog.log_detail("image_gen", f"prompt writer left out {', '.join(missing)}")
    return as_written(prompt, people)


# A rude gesture the asker wants: "flipping off the sunset", "flip him off", "middle finger", "flip the
# bird"; "flipping of the view" too, as it was typed.
RUDE_ASKED = re.compile(r"(?i)\bflip(?:s|ped|ping)?\s+(?:(?:him|her|them|me|you|us|everyone|it)\s+)?"
                        r"(?:off\b|of\s+(?=the\s+(?:view|viewer|camera)\b|you\b))"
                        r"|\bmiddle\s+fingers?\b|\bflip(?:s|ped|ping)?\s+the\s+bird\b|\bgiv(?:e|es|ing)\s+(?:\w+\s+)?the\s+finger\b")
RUDE_SAID = re.compile(r"(?i)middle\s+finger|\bflip(?:s|ped|ping)?\s+(?:\w+\s+){0,3}off\b|\bthe\s+bird\b|\bthe\s+finger\b")
RUDE_TARGET = re.compile(r"(?i)\s*(?:at\s+)?(the\s+[a-z]+|me|you|us|them|everyone|him|her)\b")


def gesture_kept(prompt: str, request: str, people: list) -> str:
    """The prompt with the middle finger the asker wanted, when it left it out: asked for "me flipping off
    the sunset", the chat model wrote "standing on a beach watching the sunset", and "flipping off the
    view" became "flipping her hair"."""
    m = RUDE_ASKED.search(request or "")
    if not m or RUDE_SAID.search(prompt):
        return prompt
    t = RUDE_TARGET.match(request, m.end())
    target = t.group(1).lower() if t and m.group(0).lower().rstrip().endswith(("off", "of")) else ""
    if target in ("", "me", "you", "us", "the view", "the camera"):
        target = "the viewer"
    if len(people) == 1:
        their = {"female": "her", "male": "his"}.get(people[0].get("drawn_as"), "their")
        gesture = f"{people[0]['name']} raising {their} middle finger at {target}"
    else:
        gesture = f"a middle finger raised at {target}"
    toollog.log_detail("image_gen", f"asked gesture put back: {gesture!r}")
    return prompt.rstrip(" .,;") + ", " + gesture + "."


def as_pictured(people: list) -> list:
    """The people, each with their name in pictures (picture_name) as their name and their own as one of
    their other names, so one_name puts it everywhere: from "MysteryGodzilla" the image model gave her a
    Godzilla tail, and the prompt writer, who saw the name too, gave her "emerald green skin tones"."""
    out = []
    for p in people:
        if p.get("picture_name") and p["picture_name"].lower() != p["name"].lower():
            toollog.log_detail("image_gen", f"{p['name']} is {p['picture_name']!r} in the picture")
            p = dict(p, name=p["picture_name"], aliases=[p["name"], *(p.get("aliases") or [])])
        out.append(p)
    return out


def mentions(text: str, name: str) -> bool:
    return re.search(r"(?i)(?<![\w-])" + re.escape(name) + r"(?![\w-])", text) is not None

def review_prompt(prompt: str, edit: bool = False) -> str:
    """Why the request may not be drawn, as the tool's reply, or "" when it may."""
    if not REVIEW_PROMPTS:
        return ""
    # A bare "make her hair pink" reads as missing context unless the reviewer knows it's a change.
    content = f"Change to an existing picture: {prompt}" if edit else prompt
    allowed, reason = safetyreview.review(PROMPT_POLICY, content, "IMAGE REQUEST",
                                          logger=lambda m: toollog.log_detail("image_gen", f"prompt review: {m}"))
    if allowed:
        return ""
    if reason.lower().startswith("character"):
        who = reason[len("character"):].strip(" :-") or "that character"
        return (f"Not drawn: {who} is someone else's copyrighted character. Offer to draw an original "
                "character in a similar style instead; if they agree, call again describing the original "
                "without naming the character.")
    return f"Error: refused - that request can't be drawn ({reason})."

def edit_prompt(change: str) -> str:
    """The change, plus keeping the rest: "mint green instead of purple" also recoloured lilac hair."""
    change = change.strip().rstrip(".")
    return change + ". Keep everything else exactly the same."

def fetch_source(url: str) -> tuple:
    """(picture bytes, "") for a picture that may be edited, or (None, the reply saying why not)."""
    host = (urllib.parse.urlparse(url).hostname or "").lower()
    if host not in EDIT_HOSTS:
        allowed = ", ".join(EDIT_HOSTS) or "nowhere: editing is off"
        return None, (f"Not edited: only pictures on {allowed} can be changed. Offer to draw a new one "
                      "from a description instead.")
    try:
        data, mime = vision.fetch_image(url)
    except (urllib.error.URLError, ValueError, OSError) as e:
        toollog.log_detail("image_gen", f"edit source unreadable: {e}")
        return None, "Error: couldn't fetch that picture to edit; check the link."
    if not mime.startswith("image/"):
        return None, "Error: that link isn't a picture."
    data, _ = vision.fit_for_model(data, mime)
    if len(data) > MAX_SOURCE:
        return None, "Error: that picture is too large to edit."
    return data, ""

def fetch_reference(url: str) -> tuple:
    """(picture bytes, "") for an edit2 style's second picture, from any public link (admins only, so
    checked by urlguard rather than IMAGE_EDIT_HOSTS), or (None, the reply saying why not)."""
    try:
        data, mime = vision.fetch_image(url)
    except (urllib.error.URLError, ValueError, OSError) as e:
        toollog.log_detail("image_gen", f"reference unreadable: {e}")
        return None, "Error: couldn't fetch the second picture; check its link."
    if not mime.startswith("image/"):
        return None, "Error: the second link isn't a picture."
    data, _ = vision.fit_for_model(data, mime)
    if len(data) > MAX_SOURCE:
        return None, "Error: the second picture is too large."
    return data, ""

def render(workflow: dict, source: bytes = None, style: dict = None, reference: bytes = None) -> tuple:
    """(image bytes, safety verdict or None, edit check or ""). The verdict and the check come with the
    image when the encoder looks at it; the texts arrive in node order, safety first."""
    log = lambda m: toollog.log_detail("image_gen", m)
    if BACKEND == "runpod":
        out = runpod.run(workflow["prompt"], POLL_TIMEOUT, log=log,
                         inputs=({SOURCE_NAME: source} | ({REFERENCE_NAME: reference} if reference else {}))
                         if source else None,
                         loras=[style_lora(style)] if style else None)
        texts = out["texts"]
        verdict = texts[0] if texts else ""
        check = texts[1] if "12" in workflow["prompt"] and len(texts) > 1 else ""
        if "16" in workflow["prompt"] and len(texts) > 1:
            log(f"second picture described as: {texts[1][:200]!r}")
        return out["images"][0], (verdict if SAFETY_CHECK == "encoder" else None), check
    if source:
        workflow["prompt"]["11"]["inputs"]["image"] = comfyui.upload(source, SOURCE_NAME, log=log)
    return comfyui.run(workflow, "images", POLL_TIMEOUT, log=log), None, ""

def edit_missed(check: str) -> bool:
    """Whether the encoder said the edit doesn't show; no answer isn't a miss."""
    return check.strip().upper().startswith("NO")

def generate_image(prompt: str, width: int, height: int, negative: str = "", requested_by: str = "",
                   image_url: str = "", people: str = "", admin: bool = False, style: str = "",
                   reference_url: str = "", request: str = "") -> str:
    if SAFETY_CHECK == "encoder" and BACKEND != "runpod":
        return "Error: IMAGE_SAFETY_CHECK encoder needs IMAGE_GEN_BACKEND runpod"
    chosen, why_not = check_style(style, bool(image_url), bool(reference_url), admin)
    if why_not:
        return why_not
    # Admins are neither capped nor counted, so the shared day total stays everyone else's.
    if admin:
        return draw(prompt, width, height, negative, image_url, people, chosen, reference_url, request, requested_by)
    over = usagecap.take("imagegen", requested_by, PER_HOUR, PER_DAY, DAY_TOTAL)
    if over:
        return over
    reply = draw(prompt, width, height, negative, image_url, people, chosen, reference_url, request, requested_by)
    if not reply.startswith("url: "):
        # Only a posted picture counts against the caps.
        usagecap.give_back("imagegen", requested_by)
    return reply

def draw(prompt: str, width: int, height: int, negative: str, image_url: str = "", people: str = "",
         style: dict = None, reference_url: str = "", request: str = "", requested_by: str = "") -> str:
    refused = review_prompt(prompt, edit=bool(image_url))
    if refused:
        return refused
    source = None
    if image_url:
        source, why_not = fetch_source(image_url)
        if source is None:
            return why_not
    reference = None
    if reference_url:
        reference, why_not = fetch_reference(reference_url)
        if reference is None:
            return why_not
    named = as_pictured(parse_people(people))
    prompt = gesture_kept(brackets_dropped(named_first(one_name(kind_named(prompt, named), named), named), named),
                          request, named)
    if not source:
        themed = themes(request, named)
        prompt = look_echo_dropped(prompt, named)
        prompt = unasked_clothes_dropped(prompt, request, named, set(themed.values()))
        named = outfit_from_request(named, request)
        if COSTUME.search(request):
            # "draw bob as a pirate": the clothes the chat model gave the pirate are the asked ones.
            named = outfit_from_prompt(prompt, named)
        named = outfit_from_theme(prompt, named, themed)
        named = borrowed_outfit(named, request, requested_by)
        prompt = worn_dropped(prompt, request, named)
    if named:
        toollog.log_detail("image_gen", f"asked for: {prompt[:300]!r}")
        toollog.log_detail("image_gen", "people: " + ", ".join(
            p["name"] + (f" (look{': ' + p['variant'] if p.get('variant') else ''})" if p.get("look")
                         else " (memories)" if p.get("notes") else "") for p in named))
    if style:
        toollog.log_detail("image_gen", f"style: {style['name']}")
    describe = False
    if source and style and "{prompt}" in style["trigger"]:
        # The LoRA's own wording with the request in it (a camera angle, an outfit), as it was trained;
        # the encoder can't judge those, so no edit check.
        change, final_prompt = "", style_change(style, prompt)
        if reference and REFERENCE_PROMPT:
            # The encoder describes the second picture's clothes: the chat model never sees it, and named
            # them from its file name or the asker's own outfit.
            describe, final_prompt = True, style["trigger"]
    elif source:
        # An edit style's LoRA was trained on its own instruction, so that is the whole edit. An edit is
        # a short instruction about the picture; expanding it would redraw the whole scene.
        change = style["trigger"] if style and style["trigger"] else dressed(prompt, named)
        final_prompt = edit_prompt(change)
        toollog.log_detail("image_gen", f"edit: {final_prompt[:600]!r}")
    else:
        change = ""
        writer_style = style or asked_style(request)
        if writer_style and not style:
            toollog.log_detail("image_gen", f"asked style, no LoRA: {writer_style['description']!r}")
        final_prompt, unbound = bind_looks(gesture_kept(refined_with_names(prompt, named, writer_style), request, named),
                                           named)
        if characters_text(unbound) and CHARACTER_FRAME.strip():
            final_prompt += "\n\n" + CHARACTER_FRAME.strip().replace("{characters}", characters_text(unbound))
        # After binding, so each look still goes on the person in the scene, not in this list.
        final_prompt = group_line(final_prompt, named) + final_prompt
        if style and style["trigger"]:
            final_prompt = f"{style['trigger']}, {final_prompt}"
        toollog.log_detail("image_gen", f"prompt: {final_prompt[:600]!r}")
    try:
        workflow = lambda: build_workflow(final_prompt, width, height, negative, SOURCE_NAME if source else "",
                                          change, style, REFERENCE_NAME if reference else "", describe)
        image_bytes, verdict, check = render(workflow(), source, style, reference)
        if source and edit_missed(check):
            # One more try, with a new seed; the second result stands either way.
            toollog.log_detail("image_gen", f"edit missed ({check.strip()[:40]!r}), trying again")
            image_bytes, verdict, check = render(workflow(), source, style, reference)
    except comfyui.ComfyCancelled:
        return comfyui.CANCELLED_REPLY
    except comfyui.ComfyError as e:
        if str(e) == "backend unreachable":
            return "Error: image backend is unavailable right now"
        if str(e) == "generation timed out" and BACKEND == "runpod":
            return COLD_REPLY
        return "Error: image generation failed"

    if verdict is None:
        is_safe, verdict = check_image_safety(image_bytes)
    else:
        is_safe = vision.says_safe(verdict)
        toollog.log_detail("image_gen", f"encoder safety verdict: {verdict[:200]!r}")
    if not is_safe:
        return (
            f"Error: generated image did not pass the safety check and was "
            f"not posted ({(verdict or 'no verdict')[:200]}). try a different prompt."
        )

    try:
        url = upload_image(image_bytes)
    except (HostingError, urllib.error.URLError, urllib.error.HTTPError, OSError) as e:
        # HostingError embeds the host's URL and raw response body.
        toollog.log_detail("image_gen", f"upload failed: {e}")
        return "Error: image generated but the upload failed"

    return f"url: {url}"

def main():
    if len(sys.argv) < 2:
        print("Usage: image_gen.py [--schema | --announce | --execute <json>]")
        sys.exit(1)

    option = sys.argv[1]

    if option == "--schema":
        print_schema()
        return

    if option == "--announce":
        try:
            args = json.loads(sys.argv[2]) if len(sys.argv) > 2 else {}
        except json.JSONDecodeError:
            args = {}
        print(announcement(args))
        return

    if option == "--execute":
        if BACKEND != "runpod" and not comfyui.online():
            print(comfyui.OFFLINE_REPLY)
            return
        if len(sys.argv) < 3:
            print("Error: Missing JSON input for execution")
            sys.exit(1)
        try:
            input_data = json.loads(sys.argv[2])
        except json.JSONDecodeError:
            print("Error: Invalid JSON input")
            sys.exit(1)

        prompt = input_data.get("prompt")
        if not prompt:
            print("Error: Missing required 'prompt' in JSON input")
            sys.exit(1)
        # 1024 is Qwen-Image 2.1's native size.
        width, height = side(input_data.get("width")), side(input_data.get("height"))

        negative = input_data.get("negative") or ""
        if not isinstance(negative, str):
            negative = ""
        print(generate_image(prompt, width, height, negative, str(input_data.get("requested_by") or ""),
                             str(input_data.get("image_url") or "").strip(), str(input_data.get("people") or ""),
                             input_data.get("requested_by_admin") is True,
                             str(input_data.get("style") or "").strip().lower(),
                             str(input_data.get("reference_url") or "").strip(),
                             str(input_data.get("request") or "")))
        return

    print("Usage: image_gen.py [--schema | --announce | --execute <json>]")
    sys.exit(1)

if __name__ == "__main__":
    main()
