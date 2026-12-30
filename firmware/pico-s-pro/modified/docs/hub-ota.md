# Updating a Pico S or Pico Pro from the Hub

Open the brewer's **Firmware** view, select the intended version, and choose **Back up and install**. The Hub saves a verified copy of the running firmware and website before transfer. Choose **Back up firmware** to save a copy without starting an upgrade. **Check for Updates** refreshes available versions immediately. **Download** saves the selected archive to your computer. Keep the idle brewer powered and reachable at its registered LAN address through both restarts. The view shows the last result after a Hub restart.

The feature is enabled in a normally started Hub. An online Pico with stable 1.0.0 or an OTA-capable development build advertises `hub_ota_v1` after checking its installed loader, recovery image, boot record and readable application. The Hub also requires an enabled registration, a unique provisioned API key, a matching firmware-reported model, and ready, idle status. Return the brewer to its top-level main menu before installation. Early development firmware reports any open settings screen as busy. The package must support protocol 1. A stored package alone does not establish eligibility.

## One-time USB setup

A brewer running stock or a development build without OTA, including the original shared 1.0.0, needs one-time USB setup. Stable 1.0.0 reports `release_channel: stable` in `/api/v1`. A brewer already provisioned with the matching older recovery can install the stable release wirelessly. The guarded installer supports a pinned historical appliance and individual units with a qualified stock backup and matching live identity and allocation layout. See [USB setup and stock restoration](macos-usb-installation.md). The owner identified the brewer previously recorded under the Pico Pro backup filename as a Pico S. Both first-install commands accept an explicit model. The backup filename is historical and does not determine model selection.

Follow the [USB guide](macos-usb-installation.md) for power-on timing, the backup, a new private report path per session and the existing API key. For that Pico S, use the following commands from this component, one programming session at a time:

```sh
sudo "$PYTHON" tools/pico_flash_install.py install --model pico-s --backup "$BACKUP" --key-file "$KEY_FILE" --firmware firmware/standalone/pico-s/pico-s-standalone.bin --output "$MAIN_REPORT"
sudo "$PYTHON" tools/pico_flash_install.py install-recovery --model pico-s --backup "$BACKUP" --key-file "$KEY_FILE" --output "$RECOVERY_REPORT"
```

The application and recovery files passed full readback on this appliance during its direct USB upgrade from 1.0.0. The recovery operation retained the active application, boot selection and device key. The Pro target retains the existing CLI default. Other appliances require their own reviewed backup and layout. Once the two writes verify, power off, disconnect USB, boot normally and check the reported model, version and OTA capability.

## Transfer and recovery

The main application authenticates the request, checks its own model, UID, operating state and current image digest, and selects recovery. Recovery runs separately with brewing outputs off and uses the saved Wi-Fi profile and API key. The Hub verifies its authenticated UID before transferring anything. Recovery writes image 2 and the five website files to fixed destinations, then reopens each file and checks its SHA-256 before selecting a trial boot. The Hub confirms the boot only after the expected brewer reports the requested application version, image digest and a ready, idle state.

On versions with OLED update status, the outgoing application shows **Installing firmware** after it selects recovery. The separate recovery image does not redraw the screen or report a percentage on it. The incoming application shows **Verifying firmware** while it checks the trial image for the Hub and **Update confirmed** after it commits the verified boot selection. On the main menu, the notice appears between the model name and menu choices for three seconds. Choosing an item dismisses it immediately. The Hub shows transfer progress, including when updating from older applications.

If the connection fails, check the machine and reconnect at its registered address. Choose the same package to retry. The Hub rechecks the files already in recovery and transfers those still missing or different. It records completion only after the trial is confirmed. Keep a copy of the original USB backup. There is one application-and-website set, so an interrupted write can leave that set incomplete. The separate recovery image stays available during payload writes. A failed boot may require a manual reset or USB recovery. Power loss during boot-record changes, GPIO behavior, wireless transfers and recovery on actual appliances still need physical testing.

## Wireless return to stock

The stable release supports `stock_restore_ota_v1` for the S/Pro unit with the measured stock flash profile. The existing authenticated recovery remains in image 1 during preparation. The idle application verifies the loaded boot chain and original identity, checks both target allocations and reserves image 3. It accepts an empty slot or its own verified reservation on retry. A different existing image blocks restoration. Only the explicit Hub restore action initiates this operation.

Recovery writes the Hub’s pinned temporary installer to image 3 and verifies it before selecting it. This independent installer holds the brewing outputs off and accepts only the two known OEM images for the verified profile. It checks the image lengths and hashes on flash before restoring the original boot selector, reads the selector back, and can then remove its own image. Once the installer is selected, an interrupted image transfer can resume there provided the filesystem and boot record remain readable. A power cut earlier, during the initial reservation, can leave an incomplete marker. In that case the original custom application stays selected and rejects the unknown file. Inspect the brewer over USB if preparation continues to fail. If power is lost after boot selection, the stock application can start before the temporary file is removed or the Hub receives the reply. An unused image 3 does not prevent this stock boot. The normal USB installer expects an empty third slot, so it may require separate inspection before another conversion.

The Hub records its last verified stage. A lost connection alone cannot confirm receipt of the boot selector or a successful OEM startup. See the [Hub restoration procedure](../../../../server/docs/firmware-packages.md#restore-the-original-pico-spro-firmware-over-wi-fi) for the final display check and USB recovery.
