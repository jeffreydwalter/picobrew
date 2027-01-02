# Taps and kegs

Open **Taps → Set up taps** and enter how many taps you have, from 1 to 24. To change the number later, choose **Actions → Tap settings**. Each tap keeps its position, including when it is empty.

## Fill a serving keg

Open a finished brew in **Brew journal** and choose **Fill a serving keg** under **Serving kegs from this brew**. This is the keg you pour from, not the one you brewed in. The beer name comes from the brew, and the style from the recipe revision used for that brew. If that revision is unavailable, you can enter the style yourself. ABV, IBU, keg size and the filled date stay blank until you enter them. To record a keg from somewhere else, open **Taps** and choose **Actions → Add a keg**. Before you set up taps, **Add a keg** appears directly on the page. A **Keg name or number** tells apart two kegs from one brew. The brew's page lists the serving kegs filled from it and which tap each one is on.

A keg is **Conditioning**, **Ready** or **Finished** when it is not on tap. Adding a keg does not put it on tap or on the guest board.

Edits to a keg or tap settings are kept in this browser as you type. Reopen the same form to resume after closing it or reloading the page. A new keg started from a brew has its own draft on that brew’s journal page. Choose **Save keg** or **Save** to update the Hub, or **Discard draft** to return to the saved values.

## Change a tap

1. Edit the keg and set its status to **Ready**.
2. On the tap, choose **Put on a keg** or **Change keg**.
3. If a keg is coming off, choose whether it is finished. Choose **Still has beer** to send it back to **Ready**.
4. Select the next keg and choose **Put on tap**. To empty the tap, choose **Leave the tap empty**, then **Take off tap**.

The Hub saves both kegs together. If either keg changed after you opened the dialog, the Hub rejects the change and the list reloads. This includes a keg taken off and put back on the same tap. To correct a keg marked finished by mistake, edit it and set it to **Ready**. A keg that goes back on keeps the date it was first tapped.

If someone else saves a keg while you are editing it, the dialog brings in their changes and keeps what you typed. If you both changed the same thing, it says so. Check the form and save again.

Take a keg off tap before you remove it. A tap must be empty before you can remove it by lowering the number of taps.

## Guest board

The guest board is off by default. Choose **Actions → Tap settings** and enable **Show the guest board** to publish it at `/#/board`. It refreshes every 30 seconds and keeps the last list during a connection drop. On a wall screen, raise the browser zoom if the text is small, or lower it if some taps are off the bottom.

Anyone who can reach the Hub's address can read the board without signing in. It shows the board name, tap numbers and each beer's name. The published look controls whether guests can read the brewery, style, description, ABV and IBU. The guest API omits each hidden field from the beer record. It also returns the time each beer was first tapped. The owner can still read and edit every beer detail under **Taps**. Private notes, keg names and numbers, keg size, linked brews and kegs that are not on tap are not included.

## Change the guest board look

The designer keeps your preview and any unsent AI request in this browser when you leave. Open the designer again to resume. If the tap list changed while you were away, the designer opens the current published look first. Choose **Restore draft** to review your earlier edits. Only **Save look** publishes the preview.

**Taps → Actions → Change board look** opens a picture of your board on a wall screen. Pick one of the looks, or turn on AI in Settings and describe your own: "a 1970s ski lodge", "bigger text and a darker background", "no IBU". Each request changes the look in the picture and keeps the rest. Your first request from **Standard** also changes the layout, because only **Standard** keeps the original one. **Undo** goes back a step. Guests see nothing until you choose **Save look**, and an open board picks it up within 30 seconds. To return to the original board, choose **Standard** and save. If a screen was already showing the board when you updated the Hub, reload it once.

A look is a template. It sets the layout, heading font, text size, colors, background pattern, borders, tap numbers and which beer details to hide. The AI can only fill in that template. It cannot add words, images, links or code, or change what is on tap. If its colors are hard to read, the Hub adjusts them, removes the pattern if it has to, and says so. Hidden details are listed under the picture, each with a button to show it again.

On a wall screen, every look except Standard spreads the taps over the whole screen. Six taps usually fit, even with long names and descriptions. If some do not, the page tells you which taps fall below the bottom of the screen. The Hub uses fonts already on the screen showing the board, so headings can look different from the picture.

You can leave a keg form, tap settings or the board designer and reopen it in the same browser to recover your edits. **Save look** publishes the recovered design to the guest board.

Your AI service gets your request, the current look and the number of taps. It does not get your tap list.

## API and export

Clients can read the same list from `GET /api/v1/tap-board`. The owner API uses `/api/v1/taps` and `/api/v1/kegs`, with revisions that reject stale edits. For `PUT /api/v1/taps/{tap}`, send the reviewed `current_keg_id` and `current_keg_revision` when taking a keg off, and the reviewed `keg_id` and `keg_revision` when putting a keg on. Use an empty ID on either side when there is no keg. To publish a look with `PUT /api/v1/taps/design`, send the current tap-list revision and the complete `design` object. Send `"design": null` with that revision to restore the standard look. A request missing `design` leaves the saved look and revision intact. `POST /api/v1/ai/assist` with `"mode": "board"` returns an unsaved one. A client can choose the `id` of a new keg, so repeating a request after a lost reply does not add a second keg. **Settings → Export brewery data** includes `tap-list.json` and `keg.json`.

Demo mode does not start on a data folder that has a real tap list and no machines. Use a separate folder for `--demo`.
