# handcar for designers

You review what a person sees: a page running on your machine, a mockup or an image. You draw a box on the spot that is wrong, and the agent fixes it.

## What you review

- A page running on your machine, at an address such as localhost:3000.
- A mockup or any other image file.
- A rendered HTML file in a folder.

handcar works on a running page or on any folder of files. You need no terminal.

## How you start

If handcar is not installed yet, paste this sentence into your agent:

```
Read https://raw.githubusercontent.com/livetemplate/handcar/main/docs/agent-setup.md, install handcar, then review mockups/home.png with it.
```

After that, say what you want in your own words. For example:

```
use handcar on my site at localhost:3000
review mockups/home.png with handcar
```

The agent prints a link. Open it on your computer or on your phone.

## What the agent does with your comments

1. You drag a box on the page or the image, and write what is wrong in that spot.
2. The agent reads each comment when you save it. On a running page, it changes the page and replies with what it changed.
3. You reload the page to see the change, and comment again if it is still wrong.
4. When the agent needs a decision from you, it asks on the page, with options to tap.

![A running page under review on a phone, with a numbered pin where the comment is](../hat-design-mobile.png)
