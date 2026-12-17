package chat

// defaultImageMessageLength is murmur's default limit for messages that
// carry an image (bytes), used until the server announces its own.
const defaultImageMessageLength = 131072

// imageMarkupOverhead is room left in the image limit for the <img> tag
// and accompanying text.
const imageMarkupOverhead = 512
