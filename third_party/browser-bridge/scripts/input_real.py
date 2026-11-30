#!/usr/bin/env python3
"""input_real.py — input REALISTA em nível de sistema (X11) para o browser-bridge.

Gera eventos de mouse/teclado indistinguíveis de humanos (isTrusted: true no
navegador) — resolve muros de UI que filtram cliques sintéticos (modais, editores
ricos) e dá aparência humana a automações (curvas de Bézier, jitter, cadência
lognormal, typos com correção).

Backends:
  - pynput (XTEST/Xlib) — primitivas de mouse/teclado, em processo;
  - xdotool (XTEST) — apenas fallback p/ caracteres não-ASCII na digitação.

Requisitos: sessão X11 (recusa em Wayland — backend futuro: ydotool/uinput).
Segurança: segurar/teclar Esc aborta qualquer ação em andamento.

Uso (CLI, saída sempre em JSON):
  input_real.py check       # diagnóstico por máquina (não move o mouse)
  input_real.py pos
  input_real.py move X Y [--dur 0.5]
  input_real.py click [X Y] [--button left|right|middle] [--clicks 2]
  input_real.py type "texto" [--wpm 45] [--typos 0.012]
  input_real.py key enter|tab|escape|backspace|...
  input_real.py scroll DX DY
"""

import argparse
import json
import math
import os
import random
import subprocess
import sys
import threading
import time


class InputAborted(Exception):
    """Esc pressionado — abortar a ação em andamento."""


_ABORT = threading.Event()
_LISTENER_STARTED = False


def _start_abort_listener():
    """Listener global de teclado: Esc sinaliza abort (observa, não bloqueia)."""
    global _LISTENER_STARTED
    if _LISTENER_STARTED:
        return
    _LISTENER_STARTED = True
    try:
        from pynput import keyboard

        def on_press(key):
            if key == keyboard.Key.esc:
                _ABORT.set()

        listener = keyboard.Listener(on_press=on_press)
        listener.daemon = True
        listener.start()
    except Exception:
        pass  # sem abort por teclado; SIGINT continua valendo


def _check_abort():
    if _ABORT.is_set():
        raise InputAborted("Esc pressionado")


def _require_x11():
    session = os.environ.get("XDG_SESSION_TYPE", "")
    if session and session != "x11":
        print(json.dumps({
            "ok": False,
            "erro": f"sessão '{session}' não suportada — input_real exige X11 (Wayland: backend ydotool planejado)",
        }))
        sys.exit(1)
    if not os.environ.get("DISPLAY"):
        print(json.dumps({"ok": False, "erro": "DISPLAY não definido"}))
        sys.exit(1)


def _smoothstep(t):
    return t * t * (3 - 2 * t)


def _cubic_bezier(p0, p1, p2, p3, t):
    u = 1 - t
    return (
        u**3 * p0[0] + 3 * u**2 * t * p1[0] + 3 * u * t**2 * p2[0] + t**3 * p3[0],
        u**3 * p0[1] + 3 * u**2 * t * p1[1] + 3 * u * t**2 * p2[1] + t**3 * p3[1],
    )


class HumanMouse:
    def __init__(self):
        from pynput.mouse import Controller

        self._ctl = Controller()
        try:
            geom = subprocess.run(["xdotool", "getdisplaygeometry"],
                                  capture_output=True, text=True, timeout=5).stdout.split()
            self._screen = (max(int(geom[0]), 1), max(int(geom[1]), 1))
        except Exception:
            self._screen = (1920, 1080)  # fallback seguro

    # ---------- primitivas ----------

    def current(self):
        return tuple(round(v) for v in self._ctl.position)

    def _warp(self, x, y):
        # clamp defensivo aos limites da tela (nunca deve disparar ValueError)
        x = max(0, min(int(x), self._screen[0] - 1))
        y = max(0, min(int(y), self._screen[1] - 1))
        self._ctl.position = (x, y)

    # ---------- realistas ----------

    def move_to(self, x, y, dur=None):
        """Move com trajetória de Bézier, velocidade ease-in-out e jitter.
        Humanos: aceleram, oscilam um pouco e desaceleram perto do alvo."""
        _check_abort()
        start = self.current()
        dx, dy = x - start[0], y - start[1]
        dist = math.hypot(dx, dy)
        if dist < 1.5:
            self._warp(x, y)
            return {"from": start, "to": (x, y), "dist": round(dist, 1), "dur": 0.0}

        t0 = time.perf_counter()
        if dur is None:
            dur = min(0.85, max(0.12, 0.10 + 0.0009 * dist + 0.22 * random.random()))

        # pontos de controle desviados perpendicularmente à reta
        ux, uy = dx / dist, dy / dist          # direção unitária
        nx, ny = -uy, ux                        # normal
        dev1 = random.uniform(-0.16, 0.16) * dist
        dev2 = random.uniform(-0.14, 0.14) * dist
        fwd1 = random.uniform(0.15, 0.4) * dist
        fwd2 = random.uniform(0.55, 0.85) * dist
        p1 = (start[0] + ux * fwd1 + nx * dev1, start[1] + uy * fwd1 + ny * dev1)
        p2 = (start[0] + ux * fwd2 + nx * dev2, start[1] + uy * fwd2 + ny * dev2)

        overshoot = 0.0
        if dist > 250 and random.random() < 0.25:
            overshoot = random.uniform(6, 14)  # passa do alvo e corrige

        target = (x + ux * overshoot, y + uy * overshoot) if overshoot else (x, y)
        steps = max(10, min(120, int(dur / 0.007)))
        for i in range(steps):
            _check_abort()
            t = _smoothstep((i + 1) / steps) + random.uniform(-0.015, 0.015)
            px, py = _cubic_bezier(start, p1, p2, target, min(max(t, 0), 1))
            px += random.uniform(-0.8, 0.8)  # tremor de mão
            py += random.uniform(-0.8, 0.8)
            self._warp(px, py)
            time.sleep(dur / steps * random.uniform(0.75, 1.35))

        if overshoot:  # correção do overshoot
            back = max(6, int(steps / 3))
            for i in range(back):
                _check_abort()
                t = _smoothstep((i + 1) / back)
                self._warp(target[0] - ux * overshoot * (1 - t),
                           target[1] - uy * overshoot * (1 - t))
                time.sleep(dur / back * random.uniform(0.8, 1.3))

        self._warp(x, y)  # pousar exato
        return {
            "from": start, "to": (x, y), "dist": round(dist, 1),
            "dur": round(time.perf_counter() - t0, 3), "overshoot": round(overshoot, 1),
        }

    def click(self, x=None, y=None, button="left", clicks=1):
        """Move (se coordenadas dadas), pausa humana e clica com press/release reais."""
        from pynput.mouse import Button

        btn = getattr(Button, button)
        info = {}
        if x is not None and y is not None:
            info["move"] = self.move_to(int(x), int(y))
        else:
            x, y = self.current()

        time.sleep(random.uniform(0.05, 0.14))  # "mirar" antes do clique
        _check_abort()
        for c in range(clicks):
            if c:  # re-aim humano entre cliques
                self._warp(x + random.uniform(-1.5, 1.5), y + random.uniform(-1.5, 1.5))
                time.sleep(random.uniform(0.09, 0.16))
            _check_abort()
            self._ctl.press(btn)
            time.sleep(random.uniform(0.045, 0.095))  # down-time do dedo
            _check_abort()
            self._ctl.release(btn)
            if c < clicks - 1:
                time.sleep(random.uniform(0.03, 0.08))  # janela de double-click
        return {"ok": True, "pos": (round(x), round(y)), "button": button, "clicks": clicks, **info}

    def scroll(self, dx, dy):
        """Rolagem em "entinhos" com ritmo irregular. Convenção natural do CLI:
        DY positivo = roda para BAIXO (igual à roda física), DX positivo = direita."""
        total = abs(dy or dx) or 1
        step_x = -1 if (dx or 0) > 0 else 1
        step_y = -1 if (dy or 0) > 0 else 1  # pynput: positivo = para cima
        for _ in range(total):
            _check_abort()
            self._ctl.scroll(step_x, step_y)
            time.sleep(random.uniform(0.02, 0.06))
        return {"ok": True, "dx": dx, "dy": dy}


class HumanKeyboard:
    _NEIGHBORS = {
        "q": "wa", "w": "qeas", "e": "wrsd", "r": "etdf", "t": "ryfg", "y": "tugh",
        "u": "yihj", "i": "uojk", "o": "iplk", "p": "ol", "a": "qszx", "s": "adzwx",
        "d": "sfex", "f": "dgcr", "g": "fhvb", "h": "gjbn", "j": "hknm", "k": "jlm",
        "l": "k", "z": "asx", "x": "zsdc", "c": "xdfv", "v": "cfgb", "b": "vghn",
        "n": "bhjm", "m": "njk",
    }

    def __init__(self):
        from pynput.keyboard import Controller

        self._ctl = Controller()
        self._disp = None       # conexão Xlib preguiçosa (remap de keysyms)
        self._spare_kc = None   # keycode livre p/ remapeamento

    def _xlib(self):
        if self._disp is None:
            from Xlib import display as _xd

            self._disp = _xd.Display()
            min_kc = self._disp.display.info.min_keycode
            max_kc = self._disp.display.info.max_keycode
            for kc in range(min_kc, max_kc + 1):
                if not any(self._disp.get_keyboard_mapping(kc, 1)[0]):
                    self._spare_kc = kc
                    break
            if self._spare_kc is None:
                self._spare_kc = max_kc
        return self._disp

    def _xdotool_char(self, ch):
        """XTEST via xdotool — resolve SHIFT e símbolos pelo keymap ATUAL.
        Não cobre keysyms ausentes do layout (ã é í —): esses vão p/ remap."""
        subprocess.run(
            ["xdotool", "type", "--clearmodifiers", "--delay", "0", "--", ch],
            check=True, capture_output=True, timeout=5,
        )

    _KEYSYM_NOMEADOS = {  # fora do Latin-1: keysymdef.h clássico
        "—": 0x2014, "–": 0x2013, "•": 0x2022, "…": 0x2026, "€": 0x20AC,
        "™": 0x2122, "©": 0x00A9, "®": 0x00AE, "°": 0x00B0, "±": 0x00B1,
        "×": 0x00D7, "÷": 0x00F7, "“": 0x201C, "”": 0x201D, "‘": 0x2018,
        "’": 0x2019, "ª": 0x00AA, "º": 0x00BA,
    }

    @staticmethod
    def _keysym_of(ch):
        """Keysym numérico p/ XChangeKeyboardMapping: Latin-1 usa o próprio
        codepoint; resto usa o range dinâmico Unicode (0x01000000 + U+)."""
        cp = ord(ch)
        if 0x00A0 <= cp <= 0x00FF:
            return cp
        if ch in HumanKeyboard._KEYSYM_NOMEADOS:
            return HumanKeyboard._KEYSYM_NOMEADOS[ch]
        if cp <= 0xFFFF:
            return 0x01000000 + cp
        raise ValueError(f"sem keysym para {ch!r}")

    def _keycode_of(self, ch):
        """Keycode do keysym no keymap ATUAL (0 = precisa de rota alternativa)."""
        d = self._xlib()
        return d.keysym_to_keycode(self._keysym_of(ch))

    def _paste_char(self, ch):
        """Char fora do keymap (ã é í — …): colagem de 1 char via clipboard.
        O Chromium só enxerga keymaps XKB — remaps core não chegam nele —
        então a colagem é a rota correta p/ esses chars. Clipboard restaurado."""
        antigo = subprocess.run(["xclip", "-selection", "clipboard", "-o"],
                                capture_output=True, timeout=5).stdout
        subprocess.run(["xclip", "-selection", "clipboard"],
                       input=ch.encode(), check=True, timeout=5)
        subprocess.run(["xdotool", "key", "--clearmodifiers", "ctrl+v"],
                       check=True, capture_output=True, timeout=5)
        time.sleep(random.uniform(0.04, 0.08))  # o app leu o paste síncrono
        if antigo:
            subprocess.run(["xclip", "-selection", "clipboard"],
                           input=antigo, check=True, timeout=5)
        time.sleep(random.uniform(0.02, 0.05))

    def type_text(self, text, wpm=45, typo_rate=0.012):
        """Digita caractere a caractere (xdotool/XTEST p/ TODOS os chars — o
        keymap real do sistema resolve acentos e símbolos) com cadência
        lognormal, pausas de pontuação e typos ocasionais corrigidos."""
        base = 60.0 / max(1, wpm * 5)  # s/char médio p/ essa WPM
        t0 = time.perf_counter()
        typos_feitos = 0
        falhas = 0
        for ch in text:
            _check_abort()
            if ch == "\n":
                self._ctl.press(_key("enter"))
                self._ctl.release(_key("enter"))
                time.sleep(random.uniform(0.15, 0.4))
                continue

            intervalo = base * random.lognormvariate(0, 0.42)

            # typo só em minúsculas ASCII (vizinho de teclado)
            if (ch in self._NEIGHBORS and random.random() < typo_rate):
                err = random.choice(self._NEIGHBORS[ch])
                self._xdotool_char(err)
                time.sleep(random.uniform(0.12, 0.26))
                _check_abort()
                self._ctl.press(_key("backspace"))
                self._ctl.release(_key("backspace"))
                time.sleep(random.uniform(0.08, 0.18))
                typos_feitos += 1

            try:
                if ord(ch) < 128:
                    self._xdotool_char(ch)          # SHIFT/símbolos pelo keymap
                elif self._keycode_of(ch):
                    self._xdotool_char(ch)          # ex.: ç no layout br
                else:
                    self._paste_char(ch)            # ã é í — … via colagem
            except Exception:
                falhas += 1

            if ch in ".,;:!?":
                intervalo += random.uniform(0.08, 0.25)

            time.sleep(intervalo)
        return {
            "ok": True, "chars": len(text), "typos": typos_feitos,
            "falhas": falhas, "via": "xdotool+pynput (colagem p/ chars fora do keymap)", "dur": round(time.perf_counter() - t0, 3),
        }

    def press_key(self, name):
        k = _key(name)
        self._ctl.press(k)
        time.sleep(random.uniform(0.04, 0.09))
        self._ctl.release(k)
        return {"ok": True, "key": name}


def _key(name):
    from pynput.keyboard import Key

    mapa = {
        "enter": Key.enter, "tab": Key.tab, "escape": Key.esc, "backspace": Key.backspace,
        "space": Key.space, "delete": Key.delete, "home": Key.home, "end": Key.end,
        "up": Key.up, "down": Key.down, "left": Key.left, "right": Key.right,
        "page_up": Key.page_up, "page_down": Key.page_down,
    }
    if name in mapa:
        return mapa[name]
    if len(name) == 1:
        return name
    raise ValueError(f"tecla desconhecida: {name}")


def cmd_check():
    """Diagnóstico por máquina: o que falta para o input realista funcionar.
    Não move o mouse nem interfere — só leitura/verificação."""
    import shutil

    itens = {}
    itens["sessao_x11"] = os.environ.get("XDG_SESSION_TYPE", "desconhecida")
    itens["display"] = "ok" if os.environ.get("DISPLAY") else "AUSENTE (X11 sem DISPLAY)"

    itens["xdotool"] = shutil.which("xdotool") or "AUSENTE (sudo apt install xdotool)"
    itens["xclip"] = shutil.which("xclip") or "AUSENTE (sudo apt install xclip — colagem de chars fora do keymap)"

    try:
        import pynput  # noqa: F401
        itens["pynput"] = "ok"
    except ImportError:
        uv = shutil.which("uv")
        pip_hint = (f"{uv} pip install --python {sys.executable} pynput"
                    if uv else "pip install pynput")
        itens["pynput"] = f"AUSENTE ({pip_hint})"

    try:
        from pynput.mouse import Controller
        pos = tuple(int(v) for v in Controller().position)
        itens["mouse"] = f"ok (cursor em {pos[0]},{pos[1]})"
    except Exception as e:
        itens["mouse"] = f"FALHOU: {e}"

    _start_abort_listener()
    itens["abort_esc"] = "ok" if _LISTENER_STARTED else "indisponível (abort só via Ctrl+C)"

    ok = (
        itens["sessao_x11"] == "x11"
        and str(itens["display"]).startswith("ok")
        and str(itens["xdotool"]).startswith("/")  # caminho do binário
        and str(itens["xclip"]).startswith("/")
        and str(itens["pynput"]).startswith("ok")
        and str(itens["mouse"]).startswith("ok")
        and str(itens["abort_esc"]).startswith("ok")
    )
    return {"ok": ok, "pronto": ok, "itens": itens}


def main():
    _require_x11()
    _start_abort_listener()
    ap = argparse.ArgumentParser(add_help=True)
    sub = ap.add_subparsers(dest="cmd", required=True)

    sub.add_parser("check")
    sub.add_parser("pos")
    p = sub.add_parser("move"); p.add_argument("x", type=int); p.add_argument("y", type=int); p.add_argument("--dur", type=float, default=None)
    p = sub.add_parser("click"); p.add_argument("x", type=int, nargs="?"); p.add_argument("y", type=int, nargs="?")
    p.add_argument("--button", default="left", choices=["left", "right", "middle"]); p.add_argument("--clicks", type=int, default=1)
    p = sub.add_parser("type"); p.add_argument("texto"); p.add_argument("--wpm", type=int, default=45); p.add_argument("--typos", type=float, default=0.012)
    p = sub.add_parser("key"); p.add_argument("nome")
    p = sub.add_parser("scroll"); p.add_argument("dx", type=int); p.add_argument("dy", type=int)

    args = ap.parse_args()
    if args.cmd == "check":  # diagnóstico roda ANTES do gate de X11 (é ele que diagnostica)
        print(json.dumps(cmd_check(), ensure_ascii=False))
        return
    _require_x11()
    _start_abort_listener()
    try:
        if args.cmd == "pos":
            out = {"ok": True, "pos": HumanMouse().current()}
        elif args.cmd == "move":
            out = HumanMouse().move_to(args.x, args.y, args.dur)
        elif args.cmd == "click":
            out = HumanMouse().click(args.x, args.y, args.button, args.clicks)
        elif args.cmd == "type":
            out = HumanKeyboard().type_text(args.texto, args.wpm, args.typos)
        elif args.cmd == "key":
            out = HumanKeyboard().press_key(args.nome)
        elif args.cmd == "scroll":
            out = HumanMouse().scroll(args.dx, args.dy)
        else:
            out = {"ok": False, "erro": "comando inválido"}
        out["aborted"] = _ABORT.is_set()
        print(json.dumps(out, ensure_ascii=False))
    except InputAborted:
        print(json.dumps({"ok": False, "aborted": True, "erro": "interrompido por Esc"}))
        sys.exit(2)
    except KeyboardInterrupt:
        print(json.dumps({"ok": False, "aborted": True, "erro": "interrompido por Ctrl+C"}))
        sys.exit(2)


if __name__ == "__main__":
    main()
