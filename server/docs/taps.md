# Taps and kegs

Open **Taps → Set up taps** and enter how many taps you have, from 1 to 24. To change the number later, choose **Actions → Tap settings**. Each tap keeps its position, including when it is empty.

## Fill a serving keg

Open a finished brew in **Brew journal** and choose **Fill a serving keg** under **Serving kegs from this brew**. This is the keg you pour from, not the one you brewed in. The beer name comes from the brew, and the style from its saved recipe. ABV, IBU, keg size and the filled date stay blank until you enter them. To record a keg from somewhere else, open **Taps** and choose **Actions → Add a keg**. Before you set up taps, **Add a keg** appears directly on the page. A **Keg name or number** tells apart two kegs from one brew. The brew's page lists the serving kegs filled from it and which tap each one is on.

A keg is **Conditioning**, **Ready** or **Finished** when it is not on tap. Adding a keg does not put it on tap or on the guest board.

## Change a tap

1. Edit the keg and set its status to **Ready**.
2. On the tap, choose **Put on a keg** or **Change keg**.
3. If a keg is coming off, choose whether it is finished. Choose **Still has beer** to send it back to **Ready**.
4. Select the next keg and choose **Put on tap**. To empty the tap, choose **Leave the tap empty**, then **Take off tap**.

The Hub saves both kegs together. If the tap or selected keg has changed since you opened the dialog, nothing is saved and the list reloads. To correct a keg marked finished by mistake, edit it and set it to **Ready**. A keg that goes back on keeps the date it was first tapped.

If someone else saves a keg while you are editing it, the dialog brings in their changes and keeps what you typed. If you both changed the same thing, it says so. Check the form and save again.

Take a keg off tap before you remove it. A tap must be empty before you can remove it by lowering the number of taps.

## Guest board

The guest board is off by default. Choose **Actions → Tap settings** and enable **Show the guest board** to publish it at `/#/board`. It refreshes every 30 seconds and keeps the last list during a connection drop. On a wall screen, raise the browser zoom if the text is small, or lower it if some taps are off the bottom.

Anyone who can reach the Hub's address can read the board without signing in. It shows the name on the guest board, tap numbers, and each beer's name, brewery, style, description, ABV and IBU. The API also returns the time each beer went on tap. Private notes, keg names and numbers, keg size, linked brews and kegs that are not on tap are not included.

## API and export

Clients can read the same list from `GET /api/v1/tap-board`. The owner API uses `/api/v1/taps` and `/api/v1/kegs`, with revisions that reject stale edits. A client can choose the `id` of a new keg, so repeating a request after a lost reply does not add a second keg. **Settings → Export brewery data** includes `tap-list.json` and `keg.json`.

Demo mode does not start on a data folder that has a real tap list and no machines. Use a separate folder for `--demo`.
