"""Junta as versões Intel e Apple Silicon em um só executável para Mac.
Uso: mac_universal.py intel arm saida"""
import struct
import sys

intel, arm, saida = sys.argv[1:]
partes = [(0x01000007, 3, open(intel, "rb").read()), (0x0100000C, 0, open(arm, "rb").read())]
ALINHA = 1 << 14
cab, corpo = struct.pack(">II", 0xCAFEBABE, len(partes)), b""
for cpu, sub, dados in partes:
    cab += struct.pack(">IIIII", cpu, sub, ALINHA + len(corpo), len(dados), 14)
    corpo += dados + b"\0" * (-len(dados) % ALINHA)
open(saida, "wb").write(cab.ljust(ALINHA, b"\0") + corpo)
