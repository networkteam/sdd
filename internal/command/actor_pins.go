package command

import "github.com/networkteam/sdd/internal/model"

type ResolveActorsCmd struct{ Changes []model.PinChange }
