# Plan: two villages

Status: steps 1 and 2 are done: ten villagers feed themselves. Step 3 is next. This is the first step toward [the game](game.md). Every number is a starting value.

**The question it answers:** is a society of simple villagers interesting to watch? If it is not, no amount of further features will help, and we should find that out early.

**The setup.** Two villages of about 10 NPCs each. One has good soil and no stone. The other has stone and poor soil. Villagers get hungry, work, store what they make, and carry what is left over to the other village to swap it.

**The test.** Watch it for 20 minutes without playing. Do you start to care whether a village gets through a shortage? Then join, and see whether you can change how it turns out.

## What is missing

| Need | Recommendation |
| --- | --- |
| Villagers | People controlled by the server instead of by a session. Their decisions are ordinary inputs (`sim.TickInputs`), under player IDs set aside for them, so they follow the same rules as players and the engine still sees every person as having a controller. They run inside the game server, in `internal/game`, not over HTTP as bots do. |
| Food you can carry | A count on people, like wood and seeds. Harvesting a plant gives food; eating takes it from what you carry. Eating straight from a plant stays. |
| Storage | One structure kind, the store, which holds food, wood and stone. People next to it put in and take out. |
| Exchange | A swap at a store: so much of this for so much of that, and both sides happen or neither does. No trade between two people yet. |
| A use for stone | The farming village has to want it. Beds and hearths cost stone already. If that is wanted only once, add a small steady need, such as tools or hearths that wear out. |
| Two places | A second village and ground that differs. The default world is 64x64, so it probably has to be bigger. |

## How a villager decides

No planning, only the first of these that applies:

1. In danger, or dark: go home and stay inside.
2. Hungry: eat what you carry, else from the store, else from the nearest plant.
3. Carrying something the village needs: bring it to the store.
4. Otherwise: do your job.

Jobs are **farmer** (plant and harvest), **gatherer** (wood or stone) and **trader** (carry surplus to the other village, swap, come back). A village has a simple view of what it is short of and hands out jobs by it.

**Prices follow from stock.** The fewer days of food a store holds, the more stone it wants for food. That is enough for a shortage in one village to be felt in the other.

Walking has to be solved here. AI creatures do not plan routes, and villagers must get through doors and around lakes. A shortest-path search over the map should do for 20 of them.

**They must be readable.** Clicking a villager shows their name, their job, what they are doing and why ("going to Northfield to swap 8 stone for food"). Each village shows its stock and how many days it will last.

## Steps

Each leaves something to look at. Stop and rethink as soon as the answer is clear.

1. **One villager who lives.** They walk home at night through a door, farm the plot and eat. *Done when* one lives for 10 days unattended. **Done** (`villagers.go`, `route.go`): on each of 12 seeds a villager lives 10 days with nobody around, is never hurt, sleeps in bed every night and is never below 48% full (`VILLAGERS=1 go test ./internal/game -run TestAVillagerLives -v`). The client shows their name and what they are doing over their head, and why in the side panel or on a click.
   - **What it showed:** there is nothing for a farmer to do. Grown plants sow the gaps in the field themselves before anyone gets to them, and plants store food without limit, so one villager needs a fraction of what 30 plants give. They spend about 70% of their time just standing by the plants. Step 2 has to make a field need work and yield less, or ten farmers will stand around instead of one.
   - A villager who dies is not replaced.
2. **A village that feeds itself.** Food to carry, the store, 10 villagers with jobs, and names and reasons in the client. *Done when* it lasts 10 days, and taking away half its field visibly hurts. **Done** (`villagers.go`, `village.go`, and harvesting, carried food and stores in `internal/sim/work.go`). On 8 seeds, ten days each with nobody around (`VILLAGE=1 go test ./internal/game -run TestAVillageFeedsItself -v`): with the whole field of 40 plants nobody starves, and the store ends with food for 5 to 8 days. Predators caught 4 of the 80 villagers, all on the way back from outside. With half the field the store is as good as empty by day 10 on every seed, and on 4 of the 8 people starve from day 9 on, up to 5 of 10.
   - Plants stop growing when they are ripe, and nothing comes up by itself in a closed room, so a field is worth what people do in it.
   - Jobs follow the store: with less than 2 days of food more villagers farm, below 1 day all of them. The rest bring whatever the village has less of, wood or stone.
   - **What it showed:** nothing uses the wood and stone, so once there are 300 of each, gatherers have nothing to do. And farmers still spend about 40% of their waking hours waiting for plants to ripen. Trade (step 3) has to give both a purpose.
   - Hunger has no effect until it kills: villagers work at full speed until the day they starve. Step 4 should change that.
3. **Two villages that need each other.** The second village, traders, and prices from stock. *Done when* goods flow both ways, and cutting the road hurts both.
   - **Doors that belong to someone**, once there are stores worth protecting. A door opens by itself for those allowed through and stays shut for others: everyone, the village (the default), or only the owner. There is no open or closed state to forget. It needs a rule for breaking in, because today anyone can take down any door. Who may pass is decided in one place for villagers (`canPass` in `route.go`).
4. **Something goes wrong.** Harvests fail now and then. Villagers go hungry, work less, and leave for the other village or die. *Done when* runs from different seeds end differently.
5. **Watch it, then play it.** Write down what happened in game.md, dull parts included, and decide what comes next from that.

## Rules to loosen

- **Protecting the village** (`keepVillage` in `village.go`) stops anyone from building or taking things there. Residents need to, and a village that nothing can happen to has no story.
- **The plot that always regrows** has to be able to fail.
- **Animal population floors** can stay for now. Villages are what is being tested.

## Not in this plan

- Money, fighting between people, theft, laws, families and births. Each waits for a reason; see [the order](game.md#how-a-civilization-grows).
- Language models.
- Keeping the world across restarts. It is needed soon after, but a 20-minute test does not need it. When it comes, what villagers remember has to be saved with the world.
- New animals, terrain or building materials.
- Replay, distributed runs and load tests for villagers.
