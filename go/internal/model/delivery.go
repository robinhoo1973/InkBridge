package model

// Transport is the delivery path that put a book on the Kindle.
type Transport string

const (
	// TransportUSB is the local path: InkBridge builds the AZW3 and copies it
	// to the mounted Kindle.
	TransportUSB Transport = "usb"
	// TransportCloud is Amazon Send to Kindle: InkBridge uploads the annotated
	// EPUB and the Kindle downloads it over Wi-Fi.
	TransportCloud Transport = "cloud"
)

// DeliveryState records how far one transport got.
type DeliveryState string

const (
	DeliveryPending    DeliveryState = "pending"
	DeliverySent       DeliveryState = "sent"       // Amazon accepted the upload
	DeliveryDownloaded DeliveryState = "downloaded" // observed on the Kindle
	DeliveryMerged     DeliveryState = "merged"     // duplicate merged into USB
	DeliveryDeleted    DeliveryState = "deleted"
	DeliveryFailed     DeliveryState = "failed"
)

// Delivery is the SQLite-backed transport ledger row for one book. It keeps
// the cloud SKU and the USB path even after a merge, so the UI can explain
// which path originally delivered the book.
type Delivery struct {
	Account     string        `json:"account,omitempty"`
	BookID      string        `json:"book_id"`
	Transport   Transport     `json:"transport"`
	State       DeliveryState `json:"state"`
	SKU         string        `json:"sku,omitempty"`
	ASIN        string        `json:"asin,omitempty"`
	Target      string        `json:"target,omitempty"`
	USBPath     string        `json:"usb_path,omitempty"`
	CloudPath   string        `json:"cloud_path,omitempty"`
	ContentHash string        `json:"content_hash,omitempty"`
	// ContentKey identifies the logical payload (book + note hash + generator
	// + format) across accounts. Empty means a pre-key legacy row.
	ContentKey string `json:"content_key,omitempty"`
	Error      string `json:"error,omitempty"`
	UpdatedAt  int64  `json:"updated_at,omitempty"`
}
