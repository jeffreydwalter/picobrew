#!/usr/bin/env python3
"""Fill complete engine histories on actual SPIFFS and a labelled ESP32 sizing model."""
import argparse
import json
from pathlib import Path
import subprocess
import sys
import tempfile

ROOT=Path(__file__).resolve().parents[1]
sys.path.insert(0,str(ROOT/'tests'))
import esp8266_adapters_native as native

ENGINE_SOURCES = ['src/' + name + '.cpp' for name in
                  ('engine', 'api', 'values', 'records', 'history', 'history_records', 'telemetry')]
Z_INCLUDE = Path('../z-series/modified/include')


def run_z_capacity(build, sdk):
    # The C filesystem and HTTP objects come from the Still run with identical
    # geometry and ABI. Rebuild all C++ units with the production Z recipe type.
    includes = [ROOT / Z_INCLUDE, ROOT / 'tests/esp8266_sdk_host', ROOT / 'include',
                ROOT / 'platform/esp8266', sdk / 'cores/esp8266', sdk / 'tools/sdk/include',
                sdk / 'tools/sdk/lwip/include']
    sources = ['src/verified_storage.cpp', 'platform/esp8266/storage.cpp',
               'tests/esp8266_capacity_test.cpp', *ENGINE_SOURCES]
    objects = [build / (name + '.o') for name in [*native.SDK_SOURCES, 'http_server']]
    executable = build / 'capacity-z-test'
    subprocess.run([
        'g++', '-std=c++11', '-O2', '-Wall', '-Wextra', '-Werror', '-DLWIP_OPEN_SRC',
        '-DPICOBREW_ESP32_SPIFFS_SIZING', '-DPICOBREW_Z_SPIFFS_SIZING',
        '-DSPIFFS_GC_MAX_RUNS=10', '-DSPIFFS_OBJ_META_LEN=4', '-DSPIFFS_USE_MAGIC_LENGTH=1',
        '-DSPIFFS_ALIGNED_OBJECT_INDEX_TABLES=0', *['-I' + str(path) for path in includes],
        *[ROOT / name for name in sources], *objects, '-o', executable,
    ], check=True)
    return json.loads(subprocess.check_output([executable], text=True))


def main():
    parser=argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--arduino',type=Path,required=True)
    parser.add_argument('--esp32-sdk',type=Path,required=True)
    parser.add_argument('--write-report',action='store_true');args=parser.parse_args()
    native.verify_sdk(args.arduino)
    pin=json.loads((ROOT/'dependencies/esp32-spiffs-sizing.json').read_text())
    for name,expected in pin['identity_sha256'].items():
        if native.digest(args.esp32_sdk/name)!=expected:raise ValueError('ESP32 sizing identity mismatch: '+name)
    with tempfile.TemporaryDirectory(prefix='picobrew-spiffs-capacity-') as directory:
        results={kind:native.build_and_run(Path(directory)/kind,args.arduino,kind)
                 for kind in ('capacity','capacity_esp32')}
        results['capacity_z'] = run_z_capacity(Path(directory) / 'capacity_esp32', args.arduino)
    files=['tests/esp8266_capacity_test.cpp','tests/esp8266_storage_test.cpp','tests/engine_bridge.cpp',
           'tests/esp8266_adapters_native.py','platform/esp8266/storage.cpp','platform/esp8266/storage.hpp',
           'include/picobrew/verified_storage.hpp','src/verified_storage.cpp',
           'include/picobrew/standalone_engine.hpp','include/picobrew/device_services.hpp',
           'include/picobrew/http_server.h','src/http_server.c','src/engine_internal.hpp','src/records.hpp',
           'src/json.hpp','src/recipe_record.hpp','tools/validate_spiffs_capacity.py','dependencies/esp8266-adapters.json',
           'dependencies/esp32-spiffs-sizing.json']
    files += ['include/picobrew/recipe_limits.hpp', str(Z_INCLUDE / 'picobrew/recipe_limits.hpp'), *ENGINE_SOURCES]
    report=dict(schema_version=1,results=results,all_supported_profiles_pass=all(r['passed'] for r in results.values()),
        source_sha256={name:native.digest(ROOT/name) for name in files},
        ferm_boundary='Actual production Engine, VerifiedStorage and raw ESP8266 adapter with all five unmodified pinned SPIFFS C sources, GC=5/metadata=0. Exact eagle.flash.2m.ld 0xFB000 region, page=256, block=8192. Physical flash is a deterministic NOR memory model.',
        still_boundary='Production Engine and shared transaction run on the same SPIFFS C implementation rebuilt with ESP32 sdkconfig GC=10/metadata=4/magic-length=1, unaligned object tables (49-byte header), page=256/block=4096. Both historical default.csv 0x16F000 and selected modified reference 0x200000 regions are measured. This is a sizing model, not execution of the ESP32 SDK filesystem binary. The smaller Ferm-region Still case deliberately measures an unsuitable partition.',
        z_boundary='The Z sizing model uses its production recipe limits and the ESP32 SPIFFS geometry of its 0x16F000 partition. Five sensors and four actuators include heater level. All 16 catalog slots are written and read back with 15 steps for cloud and full PicoPak strength/routing, followed by two 1,015-byte Program Maker generations with 20 steps and 31-byte step labels. The final catalog is read back after 4,224 samples and remount and again after 25 samples in session 2.',
        hardware_tested=False,oem_partition_map_claimed=False)
    if args.write_report:
        path=ROOT/'analysis/spiffs-capacity-validation.json';path.parent.mkdir(exist_ok=True)
        path.write_text(json.dumps(report,indent=2)+'\n')
    print(json.dumps(results,indent=2))
    if not report['all_supported_profiles_pass']:return 1
    return 0
if __name__=='__main__':raise SystemExit(main())
