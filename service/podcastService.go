package service

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io/ioutil"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/TheHippo/podcastindex"
	"github.com/akhilrex/podgrab/db"
	"github.com/akhilrex/podgrab/internal/tags"
	"github.com/akhilrex/podgrab/model"
	"github.com/antchfx/xmlquery"
	strip "github.com/grokify/html-strip-tags-go"
	"go.uber.org/zap"
	"golang.org/x/net/html/charset"
	"gorm.io/gorm"
)

var Logger *zap.SugaredLogger

func init() {
	zapper, _ := zap.NewProduction()
	Logger = zapper.Sugar()
	defer zapper.Sync()
}

func ParseOpml(content string) (model.OpmlModel, error) {
	var response model.OpmlModel
	err := unmarshalXML([]byte(content), &response)
	return response, err
}

// unmarshalXML decodes XML that may declare a non-UTF-8 charset.
// encoding/xml refuses those documents unless Decoder.CharsetReader is set,
// which surfaces as: xml: encoding "ISO-8859-1" declared but Decoder.CharsetReader is nil.
func unmarshalXML(data []byte, v interface{}) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	decoder.CharsetReader = charset.NewReaderLabel
	return decoder.Decode(v)
}

// FetchURL is
func FetchURL(url string) (model.PodcastData, []byte, error) {
	body, err := makeQuery(url)
	if err != nil {
		return model.PodcastData{}, nil, err
	}
	var response model.PodcastData
	err = unmarshalXML(body, &response)
	return response, body, err
}
func GetPodcastById(id string) *db.Podcast {
	var podcast db.Podcast

	db.GetPodcastById(id, &podcast)

	return &podcast
}
func GetPodcastItemById(id string) *db.PodcastItem {
	var podcastItem db.PodcastItem

	db.GetPodcastItemById(id, &podcastItem)

	return &podcastItem
}

func GetAllPodcastItemsByIds(podcastItemIds []string) (*[]db.PodcastItem, error) {
	return db.GetAllPodcastItemsByIds(podcastItemIds)
}
func GetAllPodcastItemsByPodcastIds(podcastIds []string) *[]db.PodcastItem {
	var podcastItems []db.PodcastItem

	db.GetAllPodcastItemsByPodcastIds(podcastIds, &podcastItems)
	return &podcastItems
}

func GetTagsByIds(ids []string) *[]db.Tag {

	tags, _ := db.GetTagsByIds(ids)

	return tags
}
func GetAllPodcasts(sorting string) *[]db.Podcast {
	var podcasts []db.Podcast
	db.GetAllPodcasts(&podcasts, sorting)

	stats, _ := db.GetPodcastEpisodeStats()

	type Key struct {
		PodcastID      string
		DownloadStatus db.DownloadStatus
	}
	countMap := make(map[Key]int)
	sizeMap := make(map[Key]int64)
	for _, stat := range *stats {
		countMap[Key{stat.PodcastID, stat.DownloadStatus}] = stat.Count
		sizeMap[Key{stat.PodcastID, stat.DownloadStatus}] = stat.Size

	}
	var toReturn []db.Podcast
	for _, podcast := range podcasts {
		podcast.DownloadedEpisodesCount = countMap[Key{podcast.ID, db.Downloaded}]
		podcast.DownloadingEpisodesCount = countMap[Key{podcast.ID, db.NotDownloaded}]
		podcast.AllEpisodesCount = podcast.DownloadedEpisodesCount + podcast.DownloadingEpisodesCount + countMap[Key{podcast.ID, db.Deleted}]

		podcast.DownloadedEpisodesSize = sizeMap[Key{podcast.ID, db.Downloaded}]
		podcast.DownloadingEpisodesSize = sizeMap[Key{podcast.ID, db.NotDownloaded}]
		podcast.AllEpisodesSize = podcast.DownloadedEpisodesSize + podcast.DownloadingEpisodesSize + sizeMap[Key{podcast.ID, db.Deleted}]

		toReturn = append(toReturn, podcast)
	}
	return &toReturn
}

func AddOpml(content string) error {
	model, err := ParseOpml(content)
	if err != nil {
		fmt.Println(err.Error())
		return errors.New("Invalid file format")
	}
	var wg sync.WaitGroup
	for _, outline := range model.Body.Outline {
		if outline.XmlUrl != "" {
			wg.Add(1)
			go func(url string) {
				defer wg.Done()
				AddPodcast(url)

			}(outline.XmlUrl)
		}

		for _, innerOutline := range outline.Outline {
			if innerOutline.XmlUrl != "" {
				wg.Add(1)
				go func(url string) {
					defer wg.Done()
					AddPodcast(url)
				}(innerOutline.XmlUrl)
			}
		}
	}
	wg.Wait()
	go RefreshEpisodes()
	return nil

}

func ExportOmpl(usePodgrabLink bool, baseUrl string) ([]byte, error) {

	podcasts := GetAllPodcasts("")

	var outlines []model.OpmlOutline
	for _, podcast := range *podcasts {

		xmlUrl := podcast.URL
		if usePodgrabLink {
			xmlUrl = fmt.Sprintf("%s/podcasts/%s/rss", baseUrl, podcast.ID)
		}

		toAdd := model.OpmlOutline{
			AttrText: podcast.Summary,
			Type:     "rss",
			XmlUrl:   xmlUrl,
			Title:    podcast.Title,
		}
		outlines = append(outlines, toAdd)
	}

	toExport := model.OpmlExportModel{
		Head: model.OpmlExportHead{
			Title:       "Podgrab Feed Export",
			DateCreated: time.Now(),
		},
		Body: model.OpmlBody{
			Outline: outlines,
		},
		Version: "2.0",
	}

	if data, err := xml.MarshalIndent(toExport, "", "    "); err == nil {
		//	fmt.Println(xml.Header + string(data))
		data = []byte(xml.Header + string(data))
		return data, err
	} else {
		return nil, err
	}
}

func getItunesImageUrl(body []byte) string {
	doc, err := xmlquery.Parse(strings.NewReader(string(body)))
	if err != nil {
		return ""
	}
	channel, err := xmlquery.Query(doc, "//channel")
	if err != nil {
		return ""
	}

	iimage := channel.SelectElement("itunes:image")
	if iimage == nil {
		return ""
	}
	for _, attr := range iimage.Attr {
		if attr.Name.Local == "href" {
			return attr.Value
		}

	}
	return ""

}

func AddPodcast(url string) (db.Podcast, error) {
	var podcast db.Podcast
	err := db.GetPodcastByURL(url, &podcast)
	setting := db.GetOrCreateSetting()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		data, body, err := FetchURL(url)
		if err != nil {
			fmt.Println(err.Error())
			Logger.Errorw("Error adding podcast", err)
			return db.Podcast{}, err
		}

		podcast := db.Podcast{
			Title:   data.Channel.Title,
			Summary: strip.StripTags(data.Channel.Summary),
			Author:  data.Channel.Author,
			Image:   data.Channel.Image.URL,
			URL:     url,
		}

		if podcast.Image == "" {
			podcast.Image = getItunesImageUrl(body)
		}

		err = db.CreatePodcast(&podcast)
		go DownloadPodcastCoverImage(podcast.Image, podcast.Title, podcast.ID)
		if setting.GenerateNFOFile {
			go CreateNfoFile(&podcast)
		}
		return podcast, err
	}

	return podcast, &model.PodcastAlreadyExistsError{Url: url}

}

func AddPodcastItems(podcast *db.Podcast, newPodcast bool) error {
	//fmt.Println("Creating: " + podcast.ID)
	data, _, err := FetchURL(podcast.URL)
	if err != nil {
		//log.Fatal(err)
		return err
	}
	setting := db.GetOrCreateSetting()
	limit := setting.InitialDownloadCount
	// if len(data.Channel.Item) < limit {
	// 	limit = len(data.Channel.Item)
	// }
	var allGuids []string
	for i := 0; i < len(data.Channel.Item); i++ {
		obj := data.Channel.Item[i]
		allGuids = append(allGuids, obj.Guid.Text)
	}

	existingItems, err := db.GetPodcastItemsByPodcastIdAndGUIDs(podcast.ID, allGuids)
	keyMap := make(map[string]int)

	for _, item := range *existingItems {
		keyMap[item.GUID] = 1
	}
	var latestDate = time.Time{}
	var itemsAdded = make(map[string]string)
	for i := 0; i < len(data.Channel.Item); i++ {
		obj := data.Channel.Item[i]
		var podcastItem db.PodcastItem
		_, keyExists := keyMap[obj.Guid.Text]
		if !keyExists {
			duration, _ := strconv.Atoi(obj.Duration)
			toParse := strings.TrimSpace(obj.PubDate)

			pubDate, _ := time.Parse(time.RFC1123Z, toParse)
			if (pubDate == time.Time{}) {
				pubDate, _ = time.Parse(time.RFC1123, toParse)
			}
			if (pubDate == time.Time{}) {
				//	RFC1123     = "Mon, 02 Jan 2006 15:04:05 MST"
				modifiedRFC1123 := "Mon, 2 Jan 2006 15:04:05 MST"
				pubDate, _ = time.Parse(modifiedRFC1123, toParse)
			}
			if (pubDate == time.Time{}) {
				//	RFC1123Z    = "Mon, 02 Jan 2006 15:04:05 -0700" // RFC1123 with numeric zone
				modifiedRFC1123Z := "Mon, 2 Jan 2006 15:04:05 -0700"
				pubDate, _ = time.Parse(modifiedRFC1123Z, toParse)
			}
			if (pubDate == time.Time{}) {
				//	RFC1123Z    = "Mon, 02 Jan 2006 15:04:05 -0700" // RFC1123 with numeric zone
				modifiedRFC1123Z := "Mon, 02 Jan 2006 15:04:05 -0700"
				pubDate, _ = time.Parse(modifiedRFC1123Z, toParse)
			}

			if (pubDate == time.Time{}) {
				fmt.Printf("Cant format date : %s", obj.PubDate)
			}

			if latestDate.Before(pubDate) {
				latestDate = pubDate
			}

			var downloadStatus db.DownloadStatus
			if setting.AutoDownload {
				if !newPodcast {
					downloadStatus = db.NotDownloaded
				} else {
					if i < limit {
						downloadStatus = db.NotDownloaded
					} else {
						downloadStatus = db.Deleted
					}
				}
			} else {
				downloadStatus = db.Deleted
			}

			if newPodcast && !setting.DownloadOnAdd {
				downloadStatus = db.Deleted
			}

			if podcast.IsPaused {
				downloadStatus = db.Deleted
			}

			summary := strip.StripTags(obj.Summary)
			if summary == "" {
				summary = strip.StripTags(obj.Description)
			}

			podcastItem = db.PodcastItem{
				PodcastID:      podcast.ID,
				Title:          obj.Title,
				Summary:        summary,
				EpisodeType:    obj.EpisodeType,
				Duration:       duration,
				PubDate:        pubDate,
				FileURL:        obj.Enclosure.URL,
				GUID:           obj.Guid.Text,
				Image:          obj.Image.Href,
				DownloadStatus: downloadStatus,
			}
			db.CreatePodcastItem(&podcastItem)
			itemsAdded[podcastItem.ID] = podcastItem.FileURL
		}
	}
	if (latestDate != time.Time{}) {
		db.UpdateLastEpisodeDateForPodcast(podcast.ID, latestDate)
	}
	//go updateSizeFromUrl(itemsAdded)
	return err
}

func updateSizeFromUrl(itemUrlMap map[string]string) {

	for id, url := range itemUrlMap {
		size, err := GetFileSizeFromUrl(url)
		if err != nil {
			size = 1
		}

		db.UpdatePodcastItemFileSize(id, size)
	}

}

func UpdateAllFileSizes() {
	items, err := db.GetAllPodcastItemsWithoutSize()
	if err != nil {
		return
	}
	for _, item := range *items {
		var size int64 = 1
		if item.DownloadStatus == db.Downloaded {
			size, _ = GetFileSize(item.DownloadPath)
		} else {
			size, _ = GetFileSizeFromUrl(item.FileURL)
		}
		db.UpdatePodcastItemFileSize(item.ID, size)
	}
}

func SetPodcastItemAsQueuedForDownload(id string) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(id, &podcastItem)
	if err != nil {
		return err
	}
	podcastItem.DownloadStatus = db.NotDownloaded

	return db.UpdatePodcastItem(&podcastItem)
}

func DownloadMissingImages() error {
	setting := db.GetOrCreateSetting()
	if !setting.DownloadEpisodeImages {
		fmt.Println("No Need To Download Images")
		return nil
	}
	items, err := db.GetAllPodcastItemsWithoutImage()
	if err != nil {
		return err
	}
	for _, item := range *items {
		downloadImageLocally(item.ID)
	}
	return nil
}

func downloadImageLocally(podcastItemId string) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(podcastItemId, &podcastItem)
	if err != nil {
		return err
	}

	path, err := DownloadImage(podcastItem.Image, podcastItem.ID, podcastItem.Podcast.Title, podcastItem.PodcastID)
	if err != nil {
		return err
	}

	podcastItem.LocalImage = path

	return db.UpdatePodcastItem(&podcastItem)
}

func SetPodcastItemBookmarkStatus(id string, bookmark bool) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(id, &podcastItem)
	if err != nil {
		return err
	}
	if bookmark {
		podcastItem.BookmarkDate = time.Now()
	} else {
		podcastItem.BookmarkDate = time.Time{}
	}
	return db.UpdatePodcastItem(&podcastItem)
}

func SetPodcastItemAsDownloaded(id string, location string) error {
	var podcastItem db.PodcastItem

	err := db.GetPodcastItemById(id, &podcastItem)
	if err != nil {
		fmt.Println("Location", err.Error())
		return err
	}

	size, err := GetFileSize(location)
	if err == nil {
		podcastItem.FileSize = size
	}

	podcastItem.DownloadDate = time.Now()
	podcastItem.DownloadPath = location
	podcastItem.DownloadStatus = db.Downloaded

	return db.UpdatePodcastItem(&podcastItem)
}
func SetPodcastItemAsNotDownloaded(id string, downloadStatus db.DownloadStatus) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(id, &podcastItem)
	if err != nil {
		return err
	}
	podcastItem.DownloadDate = time.Time{}
	podcastItem.DownloadPath = ""
	podcastItem.DownloadStatus = downloadStatus

	return db.UpdatePodcastItem(&podcastItem)
}

func SetPodcastItemPlayedStatus(id string, isPlayed bool) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(id, &podcastItem)
	if err != nil {
		return err
	}
	podcastItem.IsPlayed = isPlayed
	return db.UpdatePodcastItem(&podcastItem)
}
func SetAllEpisodesToDownload(podcastId string) error {
	var podcast db.Podcast
	err := db.GetPodcastById(podcastId, &podcast)
	if err != nil {
		return err
	}
	AddPodcastItems(&podcast, false)
	return db.SetAllEpisodesToDownload(podcastId)
}

func GetPodcastPrefix(item *db.PodcastItem, setting *db.Setting) string {
	prefix := ""
	if setting.AppendEpisodeNumberToFileName {
		seq, err := db.GetEpisodeNumber(item.ID, item.PodcastID)
		if err == nil {
			prefix = strconv.Itoa(seq)
		}
	}
	if setting.AppendDateToFileName {
		toAppend := item.PubDate.Format("2006-01-02")
		if prefix == "" {
			prefix = toAppend
		} else {
			prefix = prefix + "-" + toAppend
		}
	}
	return prefix
}
func episodeDownloadSucceeded(path string, err error) bool {
	return err == nil && path != ""
}

// episodeTagMu keeps a single-episode download from rewriting a file while a
// batch download or a retag is writing tags. Those two jobs share the download
// lock. A single download does not take that lock: holding it would make the
// batch job skip every episode.
var episodeTagMu sync.Mutex

// plexShowName is the single artist and album Plex should use for a podcast.
// Every episode of a show shares it, so the show is one artist with one album.
func plexShowName(show *db.Podcast) string {
	return strings.TrimSpace(show.Title)
}

// tagSavedEpisode writes Plex tags after the audio file is on disk.
// A failure is logged and does not change the download result.
func tagSavedEpisode(item *db.PodcastItem, path string) {
	episodeTagMu.Lock()
	defer episodeTagMu.Unlock()
	writeEpisodeTags(item, path)
}

// tagDownloadedShow rewrites every downloaded episode of a show.
// A new episode changes the track numbers of the ones already on disk.
func tagDownloadedShow(podcastID string) {
	var items []db.PodcastItem
	if err := db.GetAllPodcastItemsByPodcastId(podcastID, &items); err != nil {
		Logger.Errorw("Could not list episodes to tag", "error", err)
		return
	}
	episodeTagMu.Lock()
	defer episodeTagMu.Unlock()
	for i := range items {
		item := &items[i]
		if item.DownloadStatus != db.Downloaded || strings.TrimSpace(item.DownloadPath) == "" {
			continue
		}
		writeEpisodeTags(item, item.DownloadPath)
	}
}

func writeEpisodeTags(item *db.PodcastItem, path string) {
	name := plexShowName(&item.Podcast)
	episode := tags.Episode{
		Title:        item.Title,
		Album:        name,
		AlbumArtist:  name,
		Artist:       name,
		Genre:        "Podcast",
		ClearDate:    true,
		ClearPicture: true,
	}
	seq, err := db.GetPlexTrackNumber(item.ID, item.PodcastID)
	if err != nil {
		Logger.Errorw("Could not number episode: "+item.Title, "error", err)
	} else {
		episode.Track = seq
	}
	coverPath := filepath.Join(filepath.Dir(path), "folder.jpg")
	picture, err := os.ReadFile(coverPath)
	if err == nil {
		episode.Picture = picture
	} else if !os.IsNotExist(err) {
		Logger.Errorw("Could not read cover: "+coverPath, "error", err)
	}
	if err := tags.Write(path, episode); err != nil {
		Logger.Errorw("Could not tag episode: "+path, "error", err)
	}
}

// downloadMissingEpisodesJob is shared with retagging so the two cannot run together.
const downloadMissingEpisodesJob = "DownloadMissingEpisodes"

// ErrRetagBusy is returned when a download or retag job already holds the lock.
var ErrRetagBusy = errors.New("a download or retag is already running")

// StartRetagDownloadedEpisodes tags files already on disk.
// It returns ErrRetagBusy when the download job is locked, and otherwise returns
// before the library has been tagged.
func StartRetagDownloadedEpisodes() error {
	token, ok, err := db.TryLock(downloadMissingEpisodesJob, 120)
	if err != nil {
		return err
	}
	if !ok {
		return ErrRetagBusy
	}
	go func() {
		defer db.UnlockToken(downloadMissingEpisodesJob, token)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		go holdJobLock(ctx, cancel, token)
		tagged := retagDownloadedEpisodes(ctx)
		// Release the lease before Plex. A slow refresh must not block the next download.
		cancel()
		db.UnlockToken(downloadMissingEpisodesJob, token)
		notifyPlexAfterSavedEpisodes(tagged)
	}()
	return nil
}

func retagDownloadedEpisodes(ctx context.Context) int {
	items, err := db.GetAllPodcastItemsAlreadyDownloaded()
	if err != nil {
		Logger.Errorw("Could not list episodes to tag", "error", err)
		return 0
	}
	tagged := 0
	for i := range *items {
		if ctx.Err() != nil {
			Logger.Errorw("Stopped tagging because the download lock was lost")
			return tagged
		}
		item := &(*items)[i]
		if strings.TrimSpace(item.DownloadPath) == "" {
			continue
		}
		tagSavedEpisode(item, item.DownloadPath)
		tagged++
	}
	return tagged
}

// holdJobLock refreshes the lease so a long run is not treated as a crashed job.
// If the token no longer owns the lock, cancel stops the run that lost it.
func holdJobLock(ctx context.Context, cancel context.CancelFunc, token string) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			ok, err := db.RenewLock(downloadMissingEpisodesJob, token, 120)
			if err != nil {
				Logger.Errorw("Could not renew the download lock", "error", err)
				continue
			}
			if !ok {
				Logger.Errorw("Lost the download lock")
				cancel()
				return
			}
		}
	}
}

// downloadEpisodeFile keeps a stored DownloadPath. A new name is computed only
// when the item does not have one yet.
func downloadEpisodeFile(item *db.PodcastItem, prefix string) (string, error) {
	if strings.TrimSpace(item.DownloadPath) != "" {
		return downloadToFile(item.FileURL, item.DownloadPath, true)
	}
	return Download(item.FileURL, item.Title, item.Podcast.Title, item.PodcastID, item.ID, prefix)
}

func waitForDownloadLock() (string, error) {
	for {
		token, ok, err := db.TryLock(downloadMissingEpisodesJob, 120)
		if err != nil {
			return "", err
		}
		if ok {
			return token, nil
		}
		time.Sleep(time.Second)
	}
}

// downloadPending keeps a second cron tick from waiting behind the same lock.
var downloadPending sync.Mutex

func DownloadMissingEpisodes() error {
	if !downloadPending.TryLock() {
		fmt.Println(downloadMissingEpisodesJob + " skipped: a download is already waiting")
		return nil
	}
	defer downloadPending.Unlock()

	token, err := waitForDownloadLock()
	if err != nil {
		return err
	}
	defer db.UnlockToken(downloadMissingEpisodesJob, token)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go holdJobLock(ctx, cancel, token)
	setting := db.GetOrCreateSetting()

	data, err := db.GetAllPodcastItemsToBeDownloaded()

	fmt.Println("Processing episodes: ", strconv.Itoa(len(*data)))
	if err != nil {
		return err
	}
	var saved int32
	var wg sync.WaitGroup
	shows := map[string]struct{}{}
	var showsMu sync.Mutex
	for index, item := range *data {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		go func(item db.PodcastItem, setting db.Setting) {
			defer wg.Done()
			url, err := downloadEpisodeFile(&item, GetPodcastPrefix(&item, &setting))
			if !episodeDownloadSucceeded(url, err) {
				if err != nil {
					Logger.Errorw("Episode download failed: "+item.Title, "error", err)
				}
				return
			}
			tagSavedEpisode(&item, url)
			atomic.AddInt32(&saved, 1)
			if err := SetPodcastItemAsDownloaded(item.ID, url); err != nil {
				Logger.Errorw("Could not mark episode downloaded: "+item.Title, "error", err)
			}
			showsMu.Lock()
			shows[item.PodcastID] = struct{}{}
			showsMu.Unlock()
		}(item, *setting)

		if index%setting.MaxDownloadConcurrency == 0 {
			wg.Wait()
		}
	}
	wg.Wait()
	for id := range shows {
		tagDownloadedShow(id)
	}
	// The lease stays held until the files are tagged. Release it before the
	// Plex request so a slow refresh does not block the next download or retag.
	cancel()
	db.UnlockToken(downloadMissingEpisodesJob, token)
	notifyPlexAfterSavedEpisodes(int(atomic.LoadInt32(&saved)))
	return nil
}
func CheckMissingFiles() error {
	data, err := db.GetAllPodcastItemsAlreadyDownloaded()
	setting := db.GetOrCreateSetting()

	//fmt.Println("Processing episodes: ", strconv.Itoa(len(*data)))
	if err != nil {
		return err
	}
	for _, item := range *data {
		if strings.TrimSpace(item.DownloadPath) == "" {
			// A failed download can be stored with no path. That is not a file the user deleted.
			SetPodcastItemAsNotDownloaded(item.ID, db.NotDownloaded)
			continue
		}
		info, statErr := os.Stat(item.DownloadPath)
		if statErr != nil {
			if os.IsNotExist(statErr) {
				status := db.NotDownloaded
				if setting.DontDownloadDeletedFromDisk {
					status = db.Deleted
				}
				SetPodcastItemAsNotDownloaded(item.ID, status)
			}
			continue
		}
		if info.Size() == 0 {
			if removeErr := os.Remove(item.DownloadPath); removeErr != nil && !os.IsNotExist(removeErr) {
				Logger.Errorw("Could not remove empty episode file: "+item.DownloadPath, "error", removeErr)
			}
			SetPodcastItemAsNotDownloaded(item.ID, db.NotDownloaded)
		}
	}
	return nil
}

func DeleteEpisodeFile(podcastItemId string) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(podcastItemId, &podcastItem)

	//fmt.Println("Processing episodes: ", strconv.Itoa(len(*data)))
	if err != nil {
		return err
	}

	err = DeleteFile(podcastItem.DownloadPath)

	if err != nil && !os.IsNotExist(err) {
		fmt.Println(err.Error())
		return err
	}

	if podcastItem.LocalImage != "" {
		go DeleteFile(podcastItem.LocalImage)
	}

	return SetPodcastItemAsNotDownloaded(podcastItem.ID, db.Deleted)
}
func DownloadSingleEpisode(podcastItemId string) error {
	var podcastItem db.PodcastItem
	err := db.GetPodcastItemById(podcastItemId, &podcastItem)

	//fmt.Println("Processing episodes: ", strconv.Itoa(len(*data)))
	if err != nil {
		return err
	}

	setting := db.GetOrCreateSetting()
	SetPodcastItemAsQueuedForDownload(podcastItemId)

	url, err := downloadEpisodeFile(&podcastItem, GetPodcastPrefix(&podcastItem, setting))

	if !episodeDownloadSucceeded(url, err) {
		if err != nil {
			fmt.Println(err.Error())
			return err
		}
		return errors.New("Download path empty")
	}
	// tagSavedEpisode holds episodeTagMu for the rewrite, so this cannot overlap a retag.
	tagSavedEpisode(&podcastItem, url)
	err = SetPodcastItemAsDownloaded(podcastItem.ID, url)
	tagDownloadedShow(podcastItem.PodcastID)

	if setting.DownloadEpisodeImages {
		downloadImageLocally(podcastItem.ID)
	}
	notifyPlexAfterSavedEpisodes(1)
	return err
}

func RefreshEpisodes() error {
	var data []db.Podcast
	err := db.GetAllPodcasts(&data, "")

	if err != nil {
		return err
	}
	for _, item := range data {
		isNewPodcast := item.LastEpisode == nil
		if isNewPodcast {
			fmt.Println(item.Title)
			db.ForceSetLastEpisodeDate(item.ID)
		}
		AddPodcastItems(&item, isNewPodcast)
	}
	//	setting := db.GetOrCreateSetting()

	go DownloadMissingEpisodes()

	return nil
}

func DeletePodcastEpisodes(id string) error {
	var podcast db.Podcast

	err := db.GetPodcastById(id, &podcast)
	if err != nil {
		return err
	}
	var podcastItems []db.PodcastItem

	err = db.GetAllPodcastItemsByPodcastId(id, &podcastItems)
	if err != nil {
		return err
	}
	for _, item := range podcastItems {
		DeleteFile(item.DownloadPath)
		if item.LocalImage != "" {
			DeleteFile(item.LocalImage)
		}
		SetPodcastItemAsNotDownloaded(item.ID, db.Deleted)

	}
	return nil

}
func DeletePodcast(id string, deleteFiles bool) error {
	var podcast db.Podcast

	err := db.GetPodcastById(id, &podcast)
	if err != nil {
		return err
	}

	// Decide before deleting anything. A failed lookup must not remove episode
	// rows and then leave the podcast in place, and a shared directory must
	// survive even when this show's own files are deleted.
	removeDirectory := false
	if deleteFiles {
		shared, sharedErr := anotherPodcastUsesDirectory(id, podcast.Title)
		if sharedErr != nil {
			return sharedErr
		}
		removeDirectory = !shared
	}

	var podcastItems []db.PodcastItem

	err = db.GetAllPodcastItemsByPodcastId(id, &podcastItems)
	if err != nil {
		return err
	}
	for _, item := range podcastItems {
		if deleteFiles {
			DeleteFile(item.DownloadPath)
			if item.LocalImage != "" {
				DeleteFile(item.LocalImage)
			}

		}
		db.DeletePodcastItemById(item.ID)

	}

	// Keep Files leaves the show directory in place, including files this app
	// did not create.
	if removeDirectory {
		err = deletePodcastFolder(podcast.ID, podcast.Title)
		if err != nil {
			return err
		}
	}

	err = db.DeletePodcastById(id)
	if err != nil {
		return err
	}
	return nil

}

// anotherPodcastUsesDirectory reports whether a different podcast stores its
// episodes in the same show directory as title.
func anotherPodcastUsesDirectory(id, title string) (bool, error) {
	var podcasts []db.Podcast
	if err := db.GetAllPodcasts(&podcasts, ""); err != nil {
		return false, err
	}
	directory := podcastDirectory(title, id)
	for _, other := range podcasts {
		if other.ID == id {
			continue
		}
		if podcastDirectory(other.Title, other.ID) == directory {
			return true, nil
		}
	}
	return false, nil
}

func DeleteTag(id string) error {
	db.UntagAllByTagId(id)
	err := db.DeleteTagById(id)
	if err != nil {
		return err
	}
	return nil

}

// defaultUserAgent identifies this application when Settings has no User-Agent.
// It must not impersonate a browser or another podcast client.
const defaultUserAgent = "Podgrab (+https://github.com/etorhub/podgrab)"

func queryUserAgent() string {
	setting := db.GetOrCreateSetting()
	if len(setting.UserAgent) > 0 {
		return setting.UserAgent
	}
	return defaultUserAgent
}

func makeQuery(url string) ([]byte, error) {
	//link := "https://www.goodreads.com/search/index.xml?q=Good%27s+Omens&key=" + "jCmNlIXjz29GoB8wYsrd0w"
	//link := "https://www.goodreads.com/search/index.xml?key=jCmNlIXjz29GoB8wYsrd0w&q=Ender%27s+Game"
	fmt.Println(url)
	req, err := http.NewRequest("GET", url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", queryUserAgent())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}

	defer resp.Body.Close()
	fmt.Println("Response status:", resp.Status)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("feed request failed: %s", resp.Status)
	}
	body, err := ioutil.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}

	return body, nil

}
func GetSearchFromGpodder(pod model.GPodcast) *model.CommonSearchResultModel {
	p := new(model.CommonSearchResultModel)
	p.URL = pod.URL
	p.Image = pod.LogoURL
	p.Title = pod.Title
	p.Description = pod.Description
	return p
}
func GetSearchFromItunes(pod model.ItunesSingleResult) *model.CommonSearchResultModel {
	p := new(model.CommonSearchResultModel)
	p.URL = pod.FeedURL
	p.Image = pod.ArtworkURL600
	p.Title = pod.TrackName

	return p
}
func GetSearchFromPodcastIndex(pod *podcastindex.Podcast) *model.CommonSearchResultModel {
	p := new(model.CommonSearchResultModel)
	p.URL = pod.URL
	p.Image = pod.Image
	p.Title = pod.Title
	p.Description = pod.Description

	if pod.Categories != nil {
		values := make([]string, 0, len(pod.Categories))
		for _, val := range pod.Categories {
			values = append(values, val)
		}
		p.Categories = values
	}

	return p
}

func UpdateSettings(downloadOnAdd bool, initialDownloadCount int, autoDownload bool,
	appendDateToFileName bool, appendEpisodeNumberToFileName bool, darkMode bool, downloadEpisodeImages bool,
	generateNFOFile bool, dontDownloadDeletedFromDisk bool, baseUrl string, maxDownloadConcurrency int, userAgent string,
	plexBaseURL string, plexToken string, plexSectionID string) error {
	setting := db.GetOrCreateSetting()

	setting.AutoDownload = autoDownload
	setting.DownloadOnAdd = downloadOnAdd
	setting.InitialDownloadCount = initialDownloadCount
	setting.AppendDateToFileName = appendDateToFileName
	setting.AppendEpisodeNumberToFileName = appendEpisodeNumberToFileName
	setting.DarkMode = darkMode
	setting.DownloadEpisodeImages = downloadEpisodeImages
	setting.GenerateNFOFile = generateNFOFile
	setting.DontDownloadDeletedFromDisk = dontDownloadDeletedFromDisk
	setting.BaseUrl = baseUrl
	setting.MaxDownloadConcurrency = maxDownloadConcurrency
	setting.UserAgent = userAgent
	setting.PlexBaseURL = strings.TrimRight(strings.TrimSpace(plexBaseURL), "/")
	setting.PlexToken = strings.TrimSpace(plexToken)
	setting.PlexSectionID = strings.TrimSpace(plexSectionID)

	return db.UpdateSettings(setting)
}

func UnlockMissedJobs() {
	db.UnlockMissedJobs()
}

func AddTag(label, description string) (db.Tag, error) {

	tag, err := db.GetTagByLabel(label)

	if errors.Is(err, gorm.ErrRecordNotFound) {

		tag := db.Tag{
			Label:       label,
			Description: description,
		}

		err = db.CreateTag(&tag)
		return tag, err
	}

	return *tag, &model.TagAlreadyExistsError{Label: label}

}

func TogglePodcastPause(id string, isPaused bool) error {
	var podcast db.Podcast
	err := db.GetPodcastById(id, &podcast)
	if err != nil {
		return err
	}

	return db.TogglePodcastPauseStatus(id, isPaused)
}
