package importer

import "mini-scada/internal/assets"

const MaxImageBytes = assets.MaxImageBytes
const MaxImagePixels = assets.MaxImagePixels

type Image = assets.Image

var ValidateImage = assets.ValidateImage
var StoreImage = assets.StoreImage
var RegisterImage = assets.RegisterImage
